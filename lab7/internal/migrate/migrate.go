// Package migrate применяет SQL-миграции к PostgreSQL.
//
// Каждая миграция — файл NNN_описание.sql. Применённые версии записываются в
// таблицу schema_migrations, поэтому повторный запуск ничего не делает. Одна
// миграция выполняется в одной транзакции вместе с записью о ней: в PostgreSQL
// даже DDL откатывается, так что схема никогда не остаётся «наполовину» применённой.
package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// lockID — произвольное число для pg_advisory_lock: два экземпляра приложения,
// стартующие одновременно, не будут применять миграции параллельно.
const lockID int64 = 727_001

var fileName = regexp.MustCompile(`^(\d{3,})_([a-z0-9_]+)\.sql$`)

// Migration — одна версия схемы.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

// Load читает миграции из каталога dir файловой системы fsys и проверяет их:
// имена должны соответствовать шаблону, номера не повторяются и идут без пропусков.
func Load(fsys fs.FS, dir string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}

	var list []Migration
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := fileName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration file %q does not match NNN_name.sql", e.Name())
		}
		version, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", e.Name(), err)
		}
		if strings.TrimSpace(string(body)) == "" {
			return nil, fmt.Errorf("migration %s is empty", e.Name())
		}
		list = append(list, Migration{Version: version, Name: m[2], SQL: string(body)})
	}

	sort.Slice(list, func(i, j int) bool { return list[i].Version < list[j].Version })
	for i, m := range list {
		if i > 0 && m.Version == list[i-1].Version {
			return nil, fmt.Errorf("duplicate migration version %d", m.Version)
		}
		if m.Version != i+1 {
			return nil, fmt.Errorf("migration versions must be 1, 2, 3, ... without gaps: found %d at position %d", m.Version, i+1)
		}
	}
	return list, nil
}

// Pending возвращает миграции, которых нет среди применённых.
func Pending(all []Migration, applied map[int]bool) []Migration {
	var out []Migration
	for _, m := range all {
		if !applied[m.Version] {
			out = append(out, m)
		}
	}
	return out
}

// Up применяет все ещё не применённые миграции и возвращает их число.
func Up(ctx context.Context, db *sql.DB, all []Migration) (int, error) {
	// Блокировка привязана к соединению, поэтому работаем через одно соединение.
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("migrate: get connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		return 0, fmt.Errorf("migrate: lock: %w", err)
	}
	defer func() {
		// Контекст мог быть отменён: снимаем блокировку независимо от него.
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockID)
	}()

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER     PRIMARY KEY,
		name       TEXT        NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		return 0, fmt.Errorf("migrate: create schema_migrations: %w", err)
	}

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return 0, err
	}

	todo := Pending(all, applied)
	for _, m := range todo {
		if err := apply(ctx, conn, m); err != nil {
			return 0, err
		}
		slog.Info("migration applied", "version", m.Version, "name", m.Name)
	}
	return len(todo), nil
}

func appliedVersions(ctx context.Context, conn *sql.Conn) (map[int]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("migrate: read applied versions: %w", err)
	}
	defer rows.Close()

	applied := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("migrate: scan version: %w", err)
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

func apply(ctx context.Context, conn *sql.Conn, m Migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migration %03d_%s: begin: %w", m.Version, m.Name, err)
	}
	defer tx.Rollback() // после успешного Commit ничего не делает

	if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
		return fmt.Errorf("migration %03d_%s: %w", m.Version, m.Name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.Version, m.Name); err != nil {
		return fmt.Errorf("migration %03d_%s: record: %w", m.Version, m.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %03d_%s: commit: %w", m.Version, m.Name, err)
	}
	return nil
}
