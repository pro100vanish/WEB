package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"webapp/internal/domain"
)

// fakeRepo — mock хранилища: запоминает вызовы и возвращает заданную ошибку.
type fakeRepo struct {
	err        error
	createCnt  int
	updateCnt  int
	lastData   domain.UserData
	lastUpdate int64
}

func (f *fakeRepo) Create(_ context.Context, d domain.UserData) (domain.User, error) {
	f.createCnt++
	f.lastData = d
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: 1, Name: d.Name, Email: d.Email, Age: d.Age}, nil
}

func (f *fakeRepo) List(context.Context) ([]domain.User, error) { return nil, f.err }

func (f *fakeRepo) Get(_ context.Context, id int64) (domain.User, error) {
	return domain.User{ID: id}, f.err
}

func (f *fakeRepo) Update(_ context.Context, id int64, d domain.UserData) (domain.User, error) {
	f.updateCnt++
	f.lastUpdate = id
	f.lastData = d
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: id, Name: d.Name, Email: d.Email, Age: d.Age}, nil
}

func (f *fakeRepo) Delete(context.Context, int64) error { return f.err }

func intp(v int) *int { return &v }

func TestCreate_Validation(t *testing.T) {
	longEmail := strings.Repeat("a", 250) + "@b.cc" // 255 символов: на один больше лимита

	tests := []struct {
		name      string
		in        domain.UserData
		wantField string // пусто — ошибки быть не должно
	}{
		// обычные сценарии
		{"valid minimal", domain.UserData{Name: "Анна", Email: "anna@example.com"}, ""},
		{"valid with age", domain.UserData{Name: "Анна", Email: "anna@example.com", Age: intp(30)}, ""},

		// граничные значения name (считаются символы, не байты)
		{"name 1 char", domain.UserData{Name: "А", Email: "a@b.cc"}, "name"},
		{"name 2 chars (4 bytes)", domain.UserData{Name: "Аб", Email: "a@b.cc"}, ""},
		{"name 100 chars", domain.UserData{Name: strings.Repeat("я", 100), Email: "a@b.cc"}, ""},
		{"name 101 chars", domain.UserData{Name: strings.Repeat("я", 101), Email: "a@b.cc"}, "name"},
		{"name only spaces", domain.UserData{Name: "    ", Email: "a@b.cc"}, "name"},
		{"name empty", domain.UserData{Email: "a@b.cc"}, "name"},

		// граничные значения age
		{"age 0", domain.UserData{Name: "Анна", Email: "a@b.cc", Age: intp(0)}, "age"},
		{"age 1", domain.UserData{Name: "Анна", Email: "a@b.cc", Age: intp(1)}, ""},
		{"age 150", domain.UserData{Name: "Анна", Email: "a@b.cc", Age: intp(150)}, ""},
		{"age 151", domain.UserData{Name: "Анна", Email: "a@b.cc", Age: intp(151)}, "age"},
		{"age negative", domain.UserData{Name: "Анна", Email: "a@b.cc", Age: intp(-5)}, "age"},

		// ошибочные email
		{"email empty", domain.UserData{Name: "Анна"}, "email"},
		{"email without at", domain.UserData{Name: "Анна", Email: "anna.example.com"}, "email"},
		{"email without dot in domain", domain.UserData{Name: "Анна", Email: "anna@localhost"}, "email"},
		{"email with display name", domain.UserData{Name: "Анна", Email: "Анна <a@b.cc>"}, "email"},
		{"email too long", domain.UserData{Name: "Анна", Email: longEmail}, "email"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{}
			svc := NewUserService(repo)

			_, err := svc.Create(context.Background(), tc.in)

			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if repo.createCnt != 1 {
					t.Fatalf("repo.Create calls = %d, want 1", repo.createCnt)
				}
				return
			}

			var ve *domain.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("error = %v, want *domain.ValidationError", err)
			}
			if !hasField(ve, tc.wantField) {
				t.Fatalf("fields = %+v, want a problem with %q", ve.Fields, tc.wantField)
			}
			if repo.createCnt != 0 {
				t.Fatal("repo must not be called when validation fails")
			}
		})
	}
}

func TestCreate_ReportsAllInvalidFieldsAtOnce(t *testing.T) {
	svc := NewUserService(&fakeRepo{})
	_, err := svc.Create(context.Background(), domain.UserData{Name: "А", Email: "bad", Age: intp(999)})

	var ve *domain.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want *domain.ValidationError", err)
	}
	for _, f := range []string{"name", "email", "age"} {
		if !hasField(ve, f) {
			t.Errorf("missing problem for field %q: %+v", f, ve.Fields)
		}
	}
}

func TestCreate_NormalizesInput(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewUserService(repo)

	_, err := svc.Create(context.Background(), domain.UserData{Name: "  Анна  ", Email: "  Anna@Example.COM "})
	if err != nil {
		t.Fatal(err)
	}
	if repo.lastData.Name != "Анна" {
		t.Errorf("name = %q, want trimmed", repo.lastData.Name)
	}
	if repo.lastData.Email != "anna@example.com" {
		t.Errorf("email = %q, want lowercase and trimmed", repo.lastData.Email)
	}
}

func TestCreate_PassesRepositoryErrorsThrough(t *testing.T) {
	boom := errors.New("db down")
	for _, want := range []error{domain.ErrEmailTaken, boom} {
		svc := NewUserService(&fakeRepo{err: want})
		_, err := svc.Create(context.Background(), domain.UserData{Name: "Анна", Email: "a@b.cc"})
		if !errors.Is(err, want) {
			t.Errorf("error = %v, want %v", err, want)
		}
	}
}

func TestUpdate_ValidatesAndDelegates(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewUserService(repo)

	if _, err := svc.Update(context.Background(), 7, domain.UserData{Name: "А", Email: "a@b.cc"}); err == nil {
		t.Fatal("expected validation error")
	}
	if repo.updateCnt != 0 {
		t.Fatal("repo.Update must not be called for invalid data")
	}

	u, err := svc.Update(context.Background(), 7, domain.UserData{Name: "Анна", Email: "A@B.cc"})
	if err != nil {
		t.Fatal(err)
	}
	if repo.lastUpdate != 7 || u.ID != 7 || u.Email != "a@b.cc" {
		t.Errorf("update id=%d user=%+v", repo.lastUpdate, u)
	}
}

func TestPassThroughMethods(t *testing.T) {
	ctx := context.Background()

	svc := NewUserService(&fakeRepo{})
	if _, err := svc.List(ctx); err != nil {
		t.Errorf("List: %v", err)
	}
	if u, err := svc.Get(ctx, 3); err != nil || u.ID != 3 {
		t.Errorf("Get: %+v, %v", u, err)
	}
	if err := svc.Delete(ctx, 3); err != nil {
		t.Errorf("Delete: %v", err)
	}

	svc = NewUserService(&fakeRepo{err: domain.ErrNotFound})
	if _, err := svc.Get(ctx, 3); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get error = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(ctx, 3); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Delete error = %v, want ErrNotFound", err)
	}
}

func hasField(ve *domain.ValidationError, field string) bool {
	for _, f := range ve.Fields {
		if f.Field == field {
			return true
		}
	}
	return false
}
