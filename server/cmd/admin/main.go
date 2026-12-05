// Command admin performs the server-side management actions that are
// deliberately absent from the HTTP API: creating the space and its owner, and
// resetting a password when someone is locked out.
//
// These live here rather than behind endpoints because an unauthenticated
// "create administrator" route would let anyone claim a fresh deployment.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/platform"
	"github.com/godregion/server/internal/release"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		dbPath = flag.String("db", envOr("GOD_REGION_DB", "data/god-region.db"), "数据库路径")
		cmd    = flag.String("cmd", "", "命令: init-space | reset-password | create-invite | publish-release | promote-release | status | disable-member | enable-member | set-nickname | set-member-limit")
		space  = flag.String("space-name", "据点", "空间名称（init-space）")
		user   = flag.String("username", "", "用户名")
		name   = flag.String("display-name", "", "昵称（默认与用户名相同）")
		pass   = flag.String("password", "", "密码（留空则生成随机密码）")

		// Member management.
		force     = flag.Bool("force", false, "允许隐藏最后一个可登录的所有者账号（disable-member）")
		seatLimit = flag.Int("limit", 0, "空间成员上限（set-member-limit）")
		nickname  = flag.String("nickname", "", "新昵称（set-nickname）")

		// Release publishing.
		previewUsers = flag.String("preview-user-ids", "", "预览版接收成员 ID，逗号分隔；留空表示正式版")
		releaseID    = flag.String("release-id", "", "待转为正式版的预览版 ID（promote-release）")
		apkPath      = flag.String("apk", "", "APK 文件路径（publish-release）")
		versionName  = flag.String("version-name", "", "版本名称，如 0.1.1")
		notes        = flag.String("notes", "", "更新说明")
		versionCode  = flag.Int("version-code", 0, "版本号，必须大于已发布的最大值")
		minSDK       = flag.Int("min-sdk", 26, "最低支持的 Android API")
		minSupport   = flag.Int("min-supported-code", 1, "仍可连接服务器的最低客户端版本号")
		certSHA      = flag.String("cert-sha256", "", "签名证书 SHA-256 指纹（仅记录，便于核对）")
		inviteHours  = flag.Int("expires-in-hours", 0, "邀请码有效期小时数（create-invite，默认 48）")
		uploads      = flag.String("uploads", envOr("GOD_REGION_UPLOADS", defaultUploads(*dbPath)), "附件目录")
	)
	flag.Parse()

	if *cmd == "" {
		flag.Usage()
		return errors.New("必须指定 -cmd")
	}

	ctx := context.Background()
	db, err := platform.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := platform.Migrate(ctx, db); err != nil {
		return err
	}

	svc := auth.NewService(db, auth.NewHMACIssuer([]byte("admin-command-unused")), 1)

	switch *cmd {
	case "init-space":
		username := *user
		if username == "" {
			username = "owner"
		}
		password := *pass
		var generated bool
		if password == "" {
			var err error
			password, err = generatePassword()
			if err != nil {
				return err
			}
			generated = true
		}
		spaceID, err := svc.BootstrapSpace(ctx, *space, username, *name, password)
		if err != nil {
			return err
		}
		fmt.Println("空间已创建")
		fmt.Println("  空间 ID:", spaceID)
		fmt.Println("  用户名: ", auth.NormalizeUsername(username))
		if generated {
			fmt.Println("  初始密码:", password)
			fmt.Println()
			fmt.Println("请立即登录并修改密码。此密码只显示这一次。")
		}
		return nil

	case "reset-password":
		username := auth.NormalizeUsername(*user)
		if username == "" {
			return errors.New("必须提供 -username")
		}
		password := *pass
		var generated bool
		if password == "" {
			var err error
			password, err = generatePassword()
			if err != nil {
				return err
			}
			generated = true
		}
		if err := svc.AdminResetPassword(ctx, username, password); err != nil {
			return err
		}
		fmt.Println("密码已重置，该账号的全部会话已失效")
		if generated {
			fmt.Println("  新密码:", password)
		}
		return nil

	case "publish-release":
		if *apkPath == "" || *versionName == "" || *versionCode <= 0 {
			return errors.New("publish-release 需要 -apk、-version-name 与 -version-code")
		}
		store, err := media.NewStore(*uploads, 0)
		if err != nil {
			return err
		}
		registry := media.NewRegistry(db, 0)
		releases := release.NewStore(db)
		return publishRelease(ctx, store, registry, releases,
			*apkPath, *versionName, *notes, *certSHA, *versionCode, *minSDK, *minSupport, *previewUsers)

	case "promote-release":
		if *releaseID == "" || strings.TrimSpace(*notes) == "" {
			return errors.New("promote-release 需要 -release-id 和正式版 -notes")
		}
		rel, err := release.NewStore(db).Promote(ctx, *releaseID, *notes)
		if err != nil {
			return err
		}
		fmt.Printf("预览版已转为正式版: %s（%d）\n", rel.VersionName, rel.VersionCode)
		return nil
	case "status":
		return showStatus(ctx, db)

	case "create-invite":
		ttl := auth.InviteTTL
		if *inviteHours > 0 {
			ttl = time.Duration(*inviteHours) * time.Hour
		}
		code, _, expires, err := svc.AdminCreateInvite(ctx, *user, ttl)
		if err != nil {
			return err
		}
		fmt.Println("邀请码:", code)
		fmt.Println("有效期至:", expires.Local().Format(time.RFC3339))
		fmt.Println()
		fmt.Println("该邀请码只显示这一次，且只能使用一次。")
		return nil

	case "disable-member":
		if err := svc.AdminSetMemberStatus(ctx, *user, true, *force); err != nil {
			return err
		}
		fmt.Printf("账号 %s 已隐藏\n", auth.NormalizeUsername(*user))
		fmt.Println("  该账号不再出现在成员列表里，也不占用席位；已有会话已失效。")
		fmt.Println("  账号本身没有删除，用 enable-member 可以恢复。")
		return nil

	case "enable-member":
		if err := svc.AdminSetMemberStatus(ctx, *user, false, true); err != nil {
			return err
		}
		fmt.Printf("账号 %s 已恢复启用\n", auth.NormalizeUsername(*user))
		fmt.Println("  该账号重新占用一个席位，并会出现在成员列表中。")
		return nil

	case "set-member-limit":
		if *seatLimit <= 0 {
			return errors.New("set-member-limit 需要 -limit")
		}
		before, err := svc.AdminSetMemberLimit(ctx, *seatLimit)
		if err != nil {
			return err
		}
		fmt.Printf("成员上限已改为 %d（原 %d）\n", *seatLimit, before)
		return nil

	case "set-nickname":
		if strings.TrimSpace(*nickname) == "" {
			return errors.New("set-nickname 需要 -nickname")
		}
		before, err := svc.AdminSetNickname(ctx, *user, *nickname)
		if err != nil {
			return err
		}
		fmt.Printf("昵称已改为 %s（原 %s）\n", strings.TrimSpace(*nickname), before)
		fmt.Println("  用户名（登录名）不变；对方手机上的群聊和成员列表会随同步提示刷新。")
		return nil

	default:
		return fmt.Errorf("未知命令: %s", *cmd)
	}
}

// defaultUploads mirrors the API server's default location for attachments.
func defaultUploads(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "uploads")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// generatePassword produces a readable random password for initial delivery.
func generatePassword() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 16)
	if _, err := randRead(buf); err != nil {
		return "", err
	}
	out := make([]byte, len(buf))
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}
