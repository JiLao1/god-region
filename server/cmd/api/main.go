package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/chat"
	"github.com/godregion/server/internal/ddl"
	"github.com/godregion/server/internal/httpapi"
	"github.com/godregion/server/internal/idem"
	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/platform"
	"github.com/godregion/server/internal/release"
	"github.com/godregion/server/internal/schedule"
	synclog "github.com/godregion/server/internal/sync"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := envOr("GOD_REGION_ADDR", "127.0.0.1:18080")
	dbPath := envOr("GOD_REGION_DB", "data/god-region.db")

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return fmt.Errorf("创建数据目录: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := platform.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := platform.Migrate(ctx, db); err != nil {
		return err
	}

	secret, err := loadOrCreateSecret(dbPath)
	if err != nil {
		return err
	}

	// Argon2 concurrency is capped at 2: the deployment host has under 320 MiB
	// free and also runs unrelated services, so login bursts must not be able
	// to exhaust memory.
	authSvc := auth.NewService(db, auth.NewHMACIssuer(secret), 2)
	schedStore := schedule.NewStore(db)
	ddlStore := ddl.NewStore(db)
	chatStore := chat.NewStore(db)
	hub := chat.NewHub()
	syncStore := synclog.NewStore(db)
	idemStore := idem.NewStore(db)
	releaseStore := release.NewStore(db)

	uploadDir := envOr("GOD_REGION_UPLOADS", filepath.Join(filepath.Dir(dbPath), "uploads"))
	mediaStore, err := media.NewStore(uploadDir, 0)
	if err != nil {
		return fmt.Errorf("初始化附件目录: %w", err)
	}
	mediaRegistry := media.NewRegistry(db, 0)

	// The room is created eagerly so the first message does not have to wait
	// for it, and so a space always has exactly one conversation.
	if spaceID, _, err := firstSpace(ctx, db); err == nil && spaceID != "" {
		if _, err := chatStore.EnsureRoom(ctx, spaceID, "宿舍群聊"); err != nil {
			log.Printf("初始化群聊失败: %v", err)
		}
	}

	go runMaintenance(ctx, db, mediaStore, mediaRegistry, syncStore, idemStore)

	srv := &http.Server{
		Addr: addr,
		Handler: httpapi.New(httpapi.Options{
			DB: db, Auth: authSvc, Sched: schedStore,
			DDL: ddlStore, Chat: chatStore, Media: mediaStore, MediaDB: mediaRegistry,
			Sync: syncStore, Idem: idemStore, Releases: releaseStore, Hub: hub,
		}).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("god-region api listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// loadOrCreateSecret reads the JWT signing key, generating one on first run.
//
// The key lives beside the database with owner-only permissions rather than in
// the environment: it must survive restarts (or every token would be
// invalidated) and must not be visible in process listings.
//
// Rotation runs exactly once at deployment. The key carries a distinct prefix
// so an existing secret can be recognised without decrypting anything.
func loadOrCreateSecret(dbPath string) ([]byte, error) {
	path := filepath.Join(filepath.Dir(dbPath), "jwt.key")
	if raw, err := os.ReadFile(path); err == nil {
		if secret, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(secret) >= 32 {
			return secret, nil
		}
		log.Printf("警告: %s 内容无效，将重新生成（所有现有登录会失效）", path)
	}
	buf := make([]byte, 48)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("生成签名密钥: %w", err)
	}
	encoded := base64.RawStdEncoding.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("写入签名密钥: %w", err)
	}
	log.Printf("已生成新的签名密钥: %s", path)
	return buf, nil
}

// firstSpace returns the single space's id, if it exists.
func firstSpace(ctx context.Context, db *sql.DB) (string, string, error) {
	var id, name string
	err := db.QueryRowContext(ctx, `SELECT id, name FROM spaces ORDER BY created_at LIMIT 1`).Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return id, name, err
}

// runMaintenance performs the periodic housekeeping: collecting orphaned
// uploads, expiring idempotency records and trimming the event log.
//
// It runs hourly rather than continuously because this host is small and shared
// with other services; the work is cheap and never urgent.
func runMaintenance(ctx context.Context, db *sql.DB, store *media.Store, reg *media.Registry,
	syncStore *synclog.Store, idemStore *idem.Store) {

	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	// An immediate first pass catches whatever accumulated while stopped.
	pass := func() {
		mctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()

		if n, err := reg.CollectOrphans(mctx, store, 100); err != nil {
			log.Printf("清理孤立附件失败: %v", err)
		} else if n > 0 {
			log.Printf("已清理 %d 个孤立附件", n)
		}
		if n, err := reg.CleanupAbandonedUploads(mctx, store); err != nil {
			log.Printf("清理未完成上传失败: %v", err)
		} else if n > 0 {
			log.Printf("已清理 %d 个未完成上传", n)
		}
		if n, err := idemStore.PurgeExpired(mctx); err != nil {
			log.Printf("清理幂等记录失败: %v", err)
		} else if n > 0 {
			log.Printf("已清理 %d 条幂等记录", n)
		}
		if spaceID, _, err := firstSpace(mctx, db); err == nil && spaceID != "" {
			// Events are retained well beyond the client's reconnect horizon.
			if _, err := syncStore.PurgeBefore(mctx, spaceID, time.Now().Add(-90*24*time.Hour)); err != nil {
				log.Printf("清理同步事件失败: %v", err)
			}
		}
	}
	pass()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pass()
		}
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
