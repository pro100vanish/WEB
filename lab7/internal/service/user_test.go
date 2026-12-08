package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"webapp/internal/domain"
)

// ---- mock'и ----------------------------------------------------------------

// fakeRepo — mock хранилища: запоминает вызовы и возвращает заданные результаты.
type fakeRepo struct {
	err     error          // если задана, её возвращают все методы
	account domain.Account // результат FindAccountByEmail

	createCnt  int
	updateCnt  int
	lastData   domain.UserData
	lastHash   string
	lastUpdate int64
	lastEmail  string
}

func (f *fakeRepo) Create(_ context.Context, d domain.UserData, hash string) (domain.User, error) {
	f.createCnt++
	f.lastData, f.lastHash = d, hash
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: 1, Name: d.Name, Email: d.Email, Age: d.Age}, nil
}

func (f *fakeRepo) FindAccountByEmail(_ context.Context, email string) (domain.Account, error) {
	f.lastEmail = email
	return f.account, f.err
}

func (f *fakeRepo) List(context.Context) ([]domain.User, error) { return nil, f.err }

func (f *fakeRepo) Get(_ context.Context, id int64) (domain.User, error) {
	return domain.User{ID: id}, f.err
}

func (f *fakeRepo) Update(_ context.Context, id int64, d domain.UserData) (domain.User, error) {
	f.updateCnt++
	f.lastUpdate, f.lastData = id, d
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: id, Name: d.Name, Email: d.Email, Age: d.Age}, nil
}

func (f *fakeRepo) Delete(context.Context, int64) error { return f.err }

// fakeHasher: "хеш" — это "h:"+пароль. Считает вызовы Verify.
type fakeHasher struct{ verifyCalls int }

func (f *fakeHasher) Hash(p string) (string, error) { return "h:" + p, nil }
func (f *fakeHasher) Verify(p, hash string) bool {
	f.verifyCalls++
	return hash == "h:"+p
}

// fakeTokens: токен — это "tok-<id>".
type fakeTokens struct{ issueErr error }

func (f *fakeTokens) Issue(id int64) (string, time.Time, error) {
	if f.issueErr != nil {
		return "", time.Time{}, f.issueErr
	}
	return fmt.Sprintf("tok-%d", id), time.Unix(1_800_000_000, 0), nil
}

func (f *fakeTokens) Parse(token string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(token, "tok-"), 10, 64)
	if err != nil || !strings.HasPrefix(token, "tok-") {
		return 0, domain.ErrInvalidToken
	}
	return id, nil
}

func newSvc(repo *fakeRepo) (*UserService, *fakeHasher) {
	h := &fakeHasher{}
	return NewUserService(repo, h, &fakeTokens{}), h
}

func intp(v int) *int { return &v }

const goodPassword = "correct-horse"

// ---- Register --------------------------------------------------------------

func TestRegister_Validation(t *testing.T) {
	longEmail := strings.Repeat("a", 250) + "@b.cc" // 255 символов: на один больше лимита

	tests := []struct {
		name      string
		in        domain.RegisterData
		wantField string // пусто — ошибки быть не должно
	}{
		// обычные сценарии
		{"valid minimal", domain.RegisterData{Name: "Анна", Email: "anna@example.com", Password: goodPassword}, ""},
		{"valid with age", domain.RegisterData{Name: "Анна", Email: "anna@example.com", Password: goodPassword, Age: intp(30)}, ""},

		// name (считаются символы, не байты)
		{"name 1 char", domain.RegisterData{Name: "А", Email: "a@b.cc", Password: goodPassword}, "name"},
		{"name 2 chars (4 bytes)", domain.RegisterData{Name: "Аб", Email: "a@b.cc", Password: goodPassword}, ""},
		{"name 100 chars", domain.RegisterData{Name: strings.Repeat("я", 100), Email: "a@b.cc", Password: goodPassword}, ""},
		{"name 101 chars", domain.RegisterData{Name: strings.Repeat("я", 101), Email: "a@b.cc", Password: goodPassword}, "name"},
		{"name only spaces", domain.RegisterData{Name: "    ", Email: "a@b.cc", Password: goodPassword}, "name"},
		{"name empty", domain.RegisterData{Email: "a@b.cc", Password: goodPassword}, "name"},

		// age
		{"age 0", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword, Age: intp(0)}, "age"},
		{"age 1", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword, Age: intp(1)}, ""},
		{"age 150", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword, Age: intp(150)}, ""},
		{"age 151", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword, Age: intp(151)}, "age"},
		{"age negative", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword, Age: intp(-5)}, "age"},

		// email
		{"email empty", domain.RegisterData{Name: "Анна", Password: goodPassword}, "email"},
		{"email without at", domain.RegisterData{Name: "Анна", Email: "anna.example.com", Password: goodPassword}, "email"},
		{"email without dot in domain", domain.RegisterData{Name: "Анна", Email: "anna@localhost", Password: goodPassword}, "email"},
		{"email with display name", domain.RegisterData{Name: "Анна", Email: "Анна <a@b.cc>", Password: goodPassword}, "email"},
		{"email too long", domain.RegisterData{Name: "Анна", Email: longEmail, Password: goodPassword}, "email"},

		// password (считаются символы)
		{"password empty", domain.RegisterData{Name: "Анна", Email: "a@b.cc"}, "password"},
		{"password 7 chars", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: "1234567"}, "password"},
		{"password 8 chars", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: "12345678"}, ""},
		{"password 8 cyrillic chars", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: "парольки"}, ""},
		{"password 128 chars", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: strings.Repeat("x", 128)}, ""},
		{"password 129 chars", domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: strings.Repeat("x", 129)}, "password"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{}
			svc, _ := newSvc(repo)

			_, err := svc.Register(context.Background(), tc.in)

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

func TestRegister_ReportsAllInvalidFieldsAtOnce(t *testing.T) {
	svc, _ := newSvc(&fakeRepo{})
	_, err := svc.Register(context.Background(), domain.RegisterData{Name: "А", Email: "bad", Password: "x", Age: intp(999)})

	var ve *domain.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want *domain.ValidationError", err)
	}
	for _, f := range []string{"name", "email", "age", "password"} {
		if !hasField(ve, f) {
			t.Errorf("missing problem for field %q: %+v", f, ve.Fields)
		}
	}
}

func TestRegister_NormalizesInputAndStoresOnlyTheHash(t *testing.T) {
	repo := &fakeRepo{}
	svc, _ := newSvc(repo)

	_, err := svc.Register(context.Background(), domain.RegisterData{
		Name: "  Анна  ", Email: "  Anna@Example.COM ", Password: "  spaces kept  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo.lastData.Name != "Анна" || repo.lastData.Email != "anna@example.com" {
		t.Errorf("not normalized: %+v", repo.lastData)
	}
	if repo.lastHash != "h:  spaces kept  " {
		t.Errorf("repo got %q: password must be hashed as-is, without trimming", repo.lastHash)
	}
	if repo.lastHash == "  spaces kept  " {
		t.Error("plain password reached the repository")
	}
}

func TestRegister_PassesRepositoryErrorsThrough(t *testing.T) {
	boom := errors.New("db down")
	for _, want := range []error{domain.ErrEmailTaken, boom} {
		svc, _ := newSvc(&fakeRepo{err: want})
		_, err := svc.Register(context.Background(), domain.RegisterData{Name: "Анна", Email: "a@b.cc", Password: goodPassword})
		if !errors.Is(err, want) {
			t.Errorf("error = %v, want %v", err, want)
		}
	}
}

// ---- Login -----------------------------------------------------------------

func TestLogin_Success(t *testing.T) {
	repo := &fakeRepo{account: domain.Account{User: domain.User{ID: 7}, PasswordHash: "h:" + goodPassword}}
	svc, _ := newSvc(repo)

	s, err := svc.Login(context.Background(), "  Anna@Example.com ", goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "tok-7" || s.ExpiresAt.Unix() != 1_800_000_000 {
		t.Errorf("session = %+v", s)
	}
	if repo.lastEmail != "anna@example.com" {
		t.Errorf("email looked up as %q, want normalized", repo.lastEmail)
	}
}

func TestLogin_WrongPasswordAndUnknownEmailLookTheSame(t *testing.T) {
	ctx := context.Background()

	known := &fakeRepo{account: domain.Account{User: domain.User{ID: 7}, PasswordHash: "h:" + goodPassword}}
	svcKnown, hKnown := newSvc(known)
	_, errWrong := svcKnown.Login(ctx, "a@b.cc", "wrong-password")

	unknown := &fakeRepo{err: domain.ErrNotFound}
	svcUnknown, hUnknown := newSvc(unknown)
	_, errMissing := svcUnknown.Login(ctx, "nobody@b.cc", goodPassword)

	if !errors.Is(errWrong, domain.ErrInvalidCredentials) || !errors.Is(errMissing, domain.ErrInvalidCredentials) {
		t.Fatalf("errors = %v / %v, both must be ErrInvalidCredentials", errWrong, errMissing)
	}
	// Для несуществующего email проверка пароля всё равно выполняется (выравнивание времени).
	if hKnown.verifyCalls != 1 || hUnknown.verifyCalls != 1 {
		t.Errorf("Verify calls: known=%d unknown=%d, want 1 and 1", hKnown.verifyCalls, hUnknown.verifyCalls)
	}
}

func TestLogin_EmptyCredentialsAreRejected(t *testing.T) {
	repo := &fakeRepo{account: domain.Account{User: domain.User{ID: 7}, PasswordHash: "h:"}}
	svc, _ := newSvc(repo)
	// У аккаунта с пустым хешем (например, мигрированная старая запись) войти с пустым паролем нельзя.
	repo.account.PasswordHash = ""
	if _, err := svc.Login(context.Background(), "a@b.cc", ""); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("error = %v, want ErrInvalidCredentials", err)
	}
}

func TestLogin_InfrastructureErrorsAreNotDisguised(t *testing.T) {
	boom := errors.New("db down")
	svc, _ := newSvc(&fakeRepo{err: boom})
	if _, err := svc.Login(context.Background(), "a@b.cc", goodPassword); !errors.Is(err, boom) {
		t.Errorf("error = %v, want the db error (must become 500, not 401)", err)
	}

	repo := &fakeRepo{account: domain.Account{User: domain.User{ID: 1}, PasswordHash: "h:" + goodPassword}}
	svc = NewUserService(repo, &fakeHasher{}, &fakeTokens{issueErr: boom})
	if _, err := svc.Login(context.Background(), "a@b.cc", goodPassword); !errors.Is(err, boom) {
		t.Errorf("error = %v, want the token error", err)
	}
}

// ---- Authenticate ----------------------------------------------------------

func TestAuthenticate(t *testing.T) {
	ctx := context.Background()

	t.Run("valid token of an existing user", func(t *testing.T) {
		svc, _ := newSvc(&fakeRepo{})
		if id, err := svc.Authenticate(ctx, "tok-5"); err != nil || id != 5 {
			t.Fatalf("id=%d err=%v", id, err)
		}
	})
	t.Run("bad token", func(t *testing.T) {
		svc, _ := newSvc(&fakeRepo{})
		if _, err := svc.Authenticate(ctx, "garbage"); !errors.Is(err, domain.ErrInvalidToken) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("user was deleted after the token was issued", func(t *testing.T) {
		svc, _ := newSvc(&fakeRepo{err: domain.ErrNotFound})
		if _, err := svc.Authenticate(ctx, "tok-5"); !errors.Is(err, domain.ErrInvalidToken) {
			t.Fatalf("err=%v, want ErrInvalidToken", err)
		}
	})
	t.Run("database failure is not a 401", func(t *testing.T) {
		boom := errors.New("db down")
		svc, _ := newSvc(&fakeRepo{err: boom})
		if _, err := svc.Authenticate(ctx, "tok-5"); !errors.Is(err, boom) {
			t.Fatalf("err=%v", err)
		}
	})
}

// ---- профиль ---------------------------------------------------------------

func TestUpdate_ValidatesAndDelegates(t *testing.T) {
	repo := &fakeRepo{}
	svc, _ := newSvc(repo)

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

	svc, _ := newSvc(&fakeRepo{})
	if _, err := svc.List(ctx); err != nil {
		t.Errorf("List: %v", err)
	}
	if u, err := svc.Get(ctx, 3); err != nil || u.ID != 3 {
		t.Errorf("Get: %+v, %v", u, err)
	}
	if err := svc.Delete(ctx, 3); err != nil {
		t.Errorf("Delete: %v", err)
	}

	svc, _ = newSvc(&fakeRepo{err: domain.ErrNotFound})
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
