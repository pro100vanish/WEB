package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"webapp/internal/domain"
)

func data(name, email string) domain.UserData {
	return domain.UserData{Name: name, Email: email}
}

func TestMemory_CRUD(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()

	a, err := repo.Create(ctx, data("Анна", "a@x.io"), "h1")
	if err != nil || a.ID != 1 {
		t.Fatalf("create: %+v, %v", a, err)
	}
	b, _ := repo.Create(ctx, data("Борис", "b@x.io"), "h")
	if b.ID != 2 {
		t.Fatalf("second id = %d, want 2", b.ID)
	}

	got, err := repo.Get(ctx, 1)
	if err != nil || got.Email != "a@x.io" {
		t.Fatalf("get: %+v, %v", got, err)
	}

	list, _ := repo.List(ctx)
	if len(list) != 2 || list[0].ID != 1 || list[1].ID != 2 {
		t.Fatalf("list must be sorted by id: %+v", list)
	}

	upd, err := repo.Update(ctx, 1, data("Анна К", "ak@x.io"))
	if err != nil || upd.Name != "Анна К" || upd.CreatedAt != a.CreatedAt {
		t.Fatalf("update: %+v, %v", upd, err)
	}

	if err := repo.Delete(ctx, 1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Get(ctx, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get after delete: %v, want ErrNotFound", err)
	}
}

func TestMemory_NotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()

	if _, err := repo.Get(ctx, 42); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get: %v", err)
	}
	if _, err := repo.Update(ctx, 42, data("Анна", "a@x.io")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Update: %v", err)
	}
	if err := repo.Delete(ctx, 42); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Delete: %v", err)
	}
}

func TestMemory_EmailUniqueness(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()

	_, _ = repo.Create(ctx, data("Анна", "a@x.io"), "h1")
	b, _ := repo.Create(ctx, data("Борис", "b@x.io"), "h")

	if _, err := repo.Create(ctx, data("Другая", "a@x.io"), "h"); !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("create duplicate: %v, want ErrEmailTaken", err)
	}
	if _, err := repo.Update(ctx, b.ID, data("Борис", "a@x.io")); !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("update to taken email: %v, want ErrEmailTaken", err)
	}
	// Свой собственный email оставить можно.
	if _, err := repo.Update(ctx, b.ID, data("Борис Н", "b@x.io")); err != nil {
		t.Errorf("update with own email: %v", err)
	}
}

func TestMemory_EmailFreedAfterDeleteAndChange(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()

	a, _ := repo.Create(ctx, data("Анна", "a@x.io"), "h1")

	// После смены email старый адрес освобождается.
	_, _ = repo.Update(ctx, a.ID, data("Анна", "new@x.io"))
	if _, err := repo.Create(ctx, data("Борис", "a@x.io"), "h"); err != nil {
		t.Errorf("old email must be free after update: %v", err)
	}

	// После удаления освобождается и текущий.
	_ = repo.Delete(ctx, a.ID)
	if _, err := repo.Create(ctx, data("Вера", "new@x.io"), "h"); err != nil {
		t.Errorf("email must be free after delete: %v", err)
	}
}

// Запускайте с `go test -race`: тест проверяет безопасность при конкурентном доступе.
func TestMemory_ConcurrentCreate(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()

	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.Create(ctx, data("Пользователь", fmt.Sprintf("u%d@x.io", i)), "h"); err != nil {
				t.Errorf("create %d: %v", i, err)
			}
		}()
	}
	wg.Wait()

	list, _ := repo.List(ctx)
	if len(list) != n {
		t.Fatalf("len = %d, want %d", len(list), n)
	}
	seen := map[int64]bool{}
	for _, u := range list {
		if seen[u.ID] {
			t.Fatalf("duplicate id %d", u.ID)
		}
		seen[u.ID] = true
	}
}

func TestMemory_FindAccountByEmail(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryUserRepository()
	created, _ := repo.Create(ctx, data("Анна", "a@x.io"), "secret-hash")

	acc, err := repo.FindAccountByEmail(ctx, "a@x.io")
	if err != nil || acc.User.ID != created.ID || acc.PasswordHash != "secret-hash" {
		t.Fatalf("account = %+v, %v", acc, err)
	}
	if _, err := repo.FindAccountByEmail(ctx, "nobody@x.io"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown email: %v, want ErrNotFound", err)
	}

	// После смены email аккаунт находится по новому адресу, а по старому нет.
	_, _ = repo.Update(ctx, created.ID, data("Анна", "new@x.io"))
	if _, err := repo.FindAccountByEmail(ctx, "a@x.io"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("old email still resolves: %v", err)
	}
	if acc, err := repo.FindAccountByEmail(ctx, "new@x.io"); err != nil || acc.PasswordHash != "secret-hash" {
		t.Errorf("update must keep the password hash: %+v, %v", acc, err)
	}

	// После удаления войти нельзя.
	_ = repo.Delete(ctx, created.ID)
	if _, err := repo.FindAccountByEmail(ctx, "new@x.io"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleted user still resolves: %v", err)
	}
}
