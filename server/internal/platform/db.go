// Package platform holds cross-cutting infrastructure: database access,
// configuration and the migration runner shared by every business module.
package platform

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Open opens the SQLite database with the pragmas the contract requires:
// foreign keys enforced, WAL journaling, a write timeout, and FULL
// synchronous durability.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// A single writer keeps SQLite serialized; the four-member scale never
	// needs a wider pool and a wide pool would only cause lock contention.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
