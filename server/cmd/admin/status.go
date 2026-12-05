package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// showStatus prints what the space looks like right now.
//
// There is a case where no one can log in to check: the accounts used to set
// the space up are hidden before the real members arrive. This is the read-only
// window for that state — and the answer to "did the codes get used yet".
func showStatus(ctx context.Context, db *sql.DB) error {
	var (
		name    string
		limit   int
		created string
	)
	err := db.QueryRowContext(ctx,
		`SELECT name, member_limit, created_at FROM spaces ORDER BY created_at LIMIT 1`).
		Scan(&name, &limit, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("空间尚未初始化")
	}
	if err != nil {
		return err
	}
	fmt.Printf("空间: %s（上限 %d 人，创建于 %s）\n", name, limit, created)

	rows, err := db.QueryContext(ctx, `
SELECT display_name, username_normalized, role, status, avatar_media_id IS NOT NULL
FROM users ORDER BY status = 'ACTIVE' DESC, created_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	active, hidden := 0, 0
	fmt.Println("成员:")
	for rows.Next() {
		var displayName, username, role, status string
		var hasAvatar bool
		if err := rows.Scan(&displayName, &username, &role, &status, &hasAvatar); err != nil {
			return err
		}
		mark := "启用"
		if status == "ACTIVE" {
			active++
		} else {
			hidden++
			mark = "已隐藏"
		}
		fmt.Printf("  %-4s %-10s @%-12s %-6s 头像:%s\n", mark, displayName, username, role,
			map[bool]string{true: "有", false: "无"}[hasAvatar])
	}
	if err := rows.Err(); err != nil {
		return err
	}
	fmt.Printf("  合计 %d 个启用、%d 个隐藏（隐藏的不占席位）\n", active, hidden)

	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var codes int
	var nextExpiry sql.NullString
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*), MIN(expires_at) FROM invites
WHERE consumed_by IS NULL AND revoked_at IS NULL AND expires_at > ?`, now).
		Scan(&codes, &nextExpiry); err != nil {
		return err
	}
	fmt.Printf("可用邀请码: %d 个", codes)
	if nextExpiry.Valid {
		fmt.Printf("（最早 %s 到期）", nextExpiry.String)
	}
	fmt.Println()

	var version string
	var code int
	err = db.QueryRowContext(ctx, `
SELECT version_name, version_code FROM app_releases WHERE status = 'PUBLISHED'
ORDER BY version_code DESC LIMIT 1`).Scan(&version, &code)
	if errors.Is(err, sql.ErrNoRows) {
		fmt.Println("已发布版本: 无")
	} else if err != nil {
		return err
	} else {
		fmt.Printf("已发布版本: %s（versionCode %d）\n", version, code)
	}
	return nil
}
