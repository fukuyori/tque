// Package backup copies the live database with VACUUM INTO and rotates the
// generations (§10.1).
package backup

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tque/internal/fsutil"
	"tque/internal/sqlstore"
)

// Keep is the number of generations retained.
const Keep = 20

const prefix, suffix = "tque-", ".db"

// Copy writes a verified, durable copy of db to dst.
func Copy(ctx context.Context, db *sql.DB, dst string) error {
	tmp := dst + ".tmp"
	os.Remove(tmp)
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	if err := check(ctx, tmp); err != nil {
		return err
	}
	if err := fsutil.Sync(tmp); err != nil {
		return err
	}
	if err := fsutil.Rename(tmp, dst); err != nil {
		return err
	}
	ok = true
	return nil
}

func check(ctx context.Context, path string) error {
	c, err := sql.Open("sqlite", sqlstore.DSN(path))
	if err != nil {
		return err
	}
	defer c.Close()
	var res string
	if err := c.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("integrity check: %s", res)
	}
	return nil
}

// Run makes a new generation in dir and removes the oldest beyond Keep.
// Failed copies are not counted and are removed.
func Run(ctx context.Context, db *sql.DB, dir string, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := prefix + now.UTC().Format("20060102T150405.000000000Z") + suffix
	dst := filepath.Join(dir, name)
	if err := Copy(ctx, db, dst); err != nil {
		return "", err
	}
	return dst, prune(dir)
}

// Generations lists generation files, oldest first.
func Generations(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

func prune(dir string) error {
	gens, err := Generations(dir)
	if err != nil {
		return err
	}
	for len(gens) > Keep {
		if err := os.Remove(filepath.Join(dir, gens[0])); err != nil {
			return err
		}
		gens = gens[1:]
	}
	return nil
}

// PreMigration writes the separate backup taken before a schema migration.
func PreMigration(ctx context.Context, db *sql.DB, dir string, from int, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, fmt.Sprintf("pre-migrate-v%d-%s.db", from, now.UTC().Format("20060102T150405Z")))
	return dst, Copy(ctx, db, dst)
}
