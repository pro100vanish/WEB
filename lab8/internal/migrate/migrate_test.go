package migrate

import (
	"strings"
	"testing"
	"testing/fstest"

	"webapp/db"
)

func files(m map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range m {
		fsys["migrations/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestLoad_SortsByVersionNotByFileOrder(t *testing.T) {
	got, err := Load(files(map[string]string{
		"003_c.sql": "SELECT 3;",
		"001_a.sql": "SELECT 1;",
		"002_b.sql": "SELECT 2;",
	}), "migrations")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "a" || got[1].Name != "b" || got[2].Name != "c" {
		t.Fatalf("order = %+v", got)
	}
	if got[1].SQL != "SELECT 2;" {
		t.Errorf("sql = %q", got[1].SQL)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"gap in versions", map[string]string{"001_a.sql": "x", "003_c.sql": "x"}, "without gaps"},
		{"does not start at one", map[string]string{"002_b.sql": "x"}, "without gaps"},
		{"duplicate version", map[string]string{"001_a.sql": "x", "001_b.sql": "x"}, "duplicate"},
		{"bad name", map[string]string{"001_a.sql": "x", "notes.txt": "x"}, "does not match"},
		{"upper case name", map[string]string{"001_Create.sql": "x"}, "does not match"},
		{"empty file", map[string]string{"001_a.sql": "  \n"}, "empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(files(tc.files), "migrations")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestLoad_MissingDirectory(t *testing.T) {
	if _, err := Load(fstest.MapFS{}, "migrations"); err == nil {
		t.Fatal("expected error")
	}
}

func TestPending(t *testing.T) {
	all := []Migration{{Version: 1}, {Version: 2}, {Version: 3}}

	if got := Pending(all, map[int]bool{}); len(got) != 3 {
		t.Errorf("nothing applied: %d pending, want 3", len(got))
	}
	if got := Pending(all, map[int]bool{1: true, 2: true}); len(got) != 1 || got[0].Version != 3 {
		t.Errorf("two applied: %+v", got)
	}
	if got := Pending(all, map[int]bool{1: true, 2: true, 3: true}); len(got) != 0 {
		t.Errorf("all applied: %+v", got)
	}
}

// Проверяет настоящие миграции проекта: имена корректны, нумерация без пропусков,
// и в схеме есть то, на что рассчитывает код репозитория.
func TestRealMigrationsAreValid(t *testing.T) {
	all, err := Load(db.Migrations, db.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 2 {
		t.Fatalf("expected at least 2 migrations, got %d", len(all))
	}
	var sqlText string
	for _, m := range all {
		sqlText += m.SQL
	}
	for _, want := range []string{"CREATE TABLE users", "password_hash", "UNIQUE"} {
		if !strings.Contains(sqlText, want) {
			t.Errorf("migrations do not contain %q", want)
		}
	}
}
