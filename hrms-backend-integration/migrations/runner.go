package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.up.sql
var migrationFiles embed.FS

// Apply runs each unapplied embedded .up.sql migration in filename order.
// Each migration and its tracking record are committed atomically.
func Apply(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
        migration_name TEXT PRIMARY KEY,
        applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    )`); err != nil {
		return fmt.Errorf("create migration tracking table: %w", err)
	}

	entries, err := fs.ReadDir(migrationFiles, ".")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return migrationOrder(names[i]) < migrationOrder(names[j])
	})

	for _, name := range names {
		if err := applyOne(ctx, pool, name); err != nil {
			return err
		}
	}
	return nil
}

func migrationOrder(name string) string {
	// Feature migrations have foreign key and seed dependencies that differ from
	// their lexical filename order. Keep requested filenames and apply dependencies first.
	order := map[string]int{
		"002_leave_types.up.sql":        0,
		"002_leave_balances.up.sql":     1,
		"002_leave_policy_log.up.sql":   2,
		"002_leave_requests.up.sql":     3,
		"002_leave_seed.up.sql":         4,
		"004_expense_categories.up.sql": 0,
		"004_expense_claims.up.sql":     1,
		"004_expense_items.up.sql":      2,
		"004_expense_advances.up.sql":   3,
		"004_categories_seed.up.sql":    4,
	}
	if rank, ok := order[name]; ok {
		group := "1-"
		if strings.HasPrefix(name, "004_") {
			group = "3-"
		}
		return group + fmt.Sprintf("%03d-%s", rank, name)
	}
	base := filepath.Base(name)
	if strings.HasPrefix(base, "001_") {
		return "0-" + base
	}
	if strings.HasPrefix(base, "003_") {
		return "2-" + base
	}
	if strings.HasPrefix(base, "004_") {
		return "3-999-" + base
	}
	if strings.HasPrefix(base, "005_") {
		return "4-" + base
	}
	if strings.HasPrefix(base, "008_") {
		return "5-" + base
	}
	if strings.HasPrefix(base, "009_") || strings.HasPrefix(base, "010_") || strings.HasPrefix(base, "011_") || strings.HasPrefix(base, "012_") || strings.HasPrefix(base, "013_") || strings.HasPrefix(base, "014_") {
		return "6-" + base
	}
	return "1-999-" + base
}

func applyOne(ctx context.Context, pool *pgxpool.Pool, name string) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize migration processes; lock is released automatically on commit/rollback.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904218)`); err != nil {
		return fmt.Errorf("lock migration %s: %w", name, err)
	}
	var alreadyApplied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE migration_name=$1)`, name).Scan(&alreadyApplied); err != nil {
		return fmt.Errorf("check migration %s: %w", name, err)
	}
	if alreadyApplied {
		return tx.Commit(ctx)
	}

	contents, err := migrationFiles.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", name, err)
	}
	if _, err := tx.Exec(ctx, string(contents)); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (migration_name) VALUES ($1)`, name); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, err)
	}
	return nil
}
