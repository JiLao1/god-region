package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/release"
)

// publishRelease uploads an APK into the media store and records it as the
// current release.
//
// This lives in the admin command rather than behind an endpoint on purpose: an
// upload route that publishes builds would let any member account push a binary
// the other three phones would then be offered. Publishing stays a deliberate
// act performed with server access.
func publishRelease(
	ctx context.Context,
	store *media.Store,
	registry *media.Registry,
	releases *release.Store,
	apkPath, versionName, notes, signingCert string,
	versionCode, minSDK, minSupported int,
	previewUsers string,
) error {
	f, err := os.Open(apkPath)
	if err != nil {
		return fmt.Errorf("打开 APK 失败: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("APK 文件为空")
	}
	// Anything larger than the release limit would be refused later anyway;
	// failing here keeps the error close to the cause.
	if info.Size() > media.MaxBytesFor(media.PurposeRelease) {
		return fmt.Errorf("APK 超过 %d 字节上限", media.MaxBytesFor(media.PurposeRelease))
	}

	// The space is needed because media rows are space-scoped. This app has
	// exactly one space, so the single owner is the uploader of record.
	spaceID, ownerID, err := releases.SpaceOwner(ctx)
	if err != nil {
		return err
	}

	name := filepath.Base(apkPath)
	obj, err := registry.Begin(ctx, spaceID, ownerID, media.PurposeRelease,
		name, "application/vnd.android.package-archive", info.Size())
	if err != nil {
		return fmt.Errorf("创建上传记录失败: %w", err)
	}
	// The bytes are written under the key minted at reservation time, so the
	// recorded object and the file on disk agree.
	result, err := store.WriteTo(obj.StorageKey, f, media.MaxBytesFor(media.PurposeRelease))
	if err != nil {
		_ = registry.Cancel(ctx, spaceID, ownerID, obj.ID)
		return fmt.Errorf("写入 APK 失败: %w", err)
	}

	// Compute the digest here as well: the stored one is what every client
	// verifies against, so it must not be able to come from a stale record.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return err
	}
	computed := hex.EncodeToString(hasher.Sum(nil))
	if computed != result.SHA256 {
		return fmt.Errorf("APK 校验值不一致，写入可能被截断")
	}

	if err := registry.Complete(ctx, obj.ID, result.SizeBytes, computed); err != nil {
		_ = store.Remove(result.StorageKey)
		return fmt.Errorf("确认上传失败: %w", err)
	}

	candidate := &release.Release{
		VersionCode:       versionCode,
		VersionName:       versionName,
		MinSDK:            minSDK,
		MinSupportedCode:  minSupported,
		APKMediaID:        obj.ID,
		SigningCertSHA256: strings.ReplaceAll(strings.ToUpper(signingCert), ":", ""),
		Notes:             notes,
	}
	var rel *release.Release
	if strings.TrimSpace(previewUsers) == "" {
		rel, err = releases.Publish(ctx, candidate)
	} else {
		users := strings.Split(previewUsers, ",")
		for i := range users {
			users[i] = strings.TrimSpace(users[i])
		}
		rel, err = releases.PublishPreview(ctx, candidate, users)
	}
	if err != nil {
		_ = store.Remove(result.StorageKey)
		return err
	}

	fmt.Println("版本已发布")
	fmt.Printf("  versionCode: %d\n", rel.VersionCode)
	fmt.Printf("  versionName: %s\n", rel.VersionName)
	fmt.Printf("  大小:        %.1f MiB\n", float64(rel.SizeBytes)/(1<<20))
	fmt.Printf("  SHA-256:     %s\n", rel.SHA256)
	fmt.Printf("  minSdk:      %d\n", rel.MinSDK)
	fmt.Println()
	if rel.Channel == release.ChannelPreview {
		fmt.Println("预览版已定向发布，仅指定成员可检查和下载更新。")
	} else {
		fmt.Println("全部成员可在应用内检查更新。")
	}
	return nil
}
