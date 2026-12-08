// Package service содержит бизнес-логику. Он знает о предметной области, но
// ничего не знает ни про HTTP, ни про конкретную базу данных.
package service

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"webapp/internal/domain"
)

// UserRepository — то, что сервису нужно от хранилища. Интерфейс объявлен
// здесь, у потребителя, поэтому реализации (память, PostgreSQL) подключаются
// снаружи, а в тестах подменяются заглушками.
type UserRepository interface {
	Create(ctx context.Context, d domain.UserData, passwordHash string) (domain.User, error)
	FindAccountByEmail(ctx context.Context, email string) (domain.Account, error)
	List(ctx context.Context) ([]domain.User, error)
	Get(ctx context.Context, id int64) (domain.User, error)
	Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error)
	Delete(ctx context.Context, id int64) error
}

// PasswordHasher хеширует и проверяет пароли.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, hash string) bool
}

// TokenManager выпускает и проверяет токены доступа.
type TokenManager interface {
	Issue(userID int64) (token string, expiresAt time.Time, err error)
	Parse(token string) (userID int64, err error)
}

const (
	minPasswordLen = 8
	maxPasswordLen = 128
)

type UserService struct {
	repo   UserRepository
	hasher PasswordHasher
	tokens TokenManager

	// dummyHash нужен, чтобы вход с несуществующим email занимал столько же
	// времени, сколько вход с неверным паролем (иначе по времени ответа можно
	// узнать, какие адреса зарегистрированы).
	dummyHash string
}

// NewUserService — внедрение зависимостей через конструктор (Dependency Injection).
func NewUserService(repo UserRepository, hasher PasswordHasher, tokens TokenManager) *UserService {
	dummy, _ := hasher.Hash("dummy password for constant-time login")
	return &UserService{repo: repo, hasher: hasher, tokens: tokens, dummyHash: dummy}
}

// Register создаёт пользователя. Пароль хранится только в виде хеша.
func (s *UserService) Register(ctx context.Context, r domain.RegisterData) (domain.User, error) {
	data := domain.UserData{Name: r.Name, Email: r.Email, Age: r.Age}
	fields := validateProfile(&data)

	if n := utf8.RuneCountInString(r.Password); n < minPasswordLen || n > maxPasswordLen {
		fields = append(fields, domain.FieldError{Field: "password", Message: "must be between 8 and 128 characters"})
	} else if hasNUL(r.Password) {
		fields = append(fields, domain.FieldError{Field: "password", Message: nulMessage})
	}
	if len(fields) > 0 {
		return domain.User{}, &domain.ValidationError{Fields: fields}
	}

	hash, err := s.hasher.Hash(r.Password)
	if err != nil {
		return domain.User{}, err
	}
	return s.repo.Create(ctx, data, hash) // уникальность email проверяет хранилище
}

// Login проверяет email и пароль и выдаёт токен. На любую ошибку входа
// отвечает одинаково: domain.ErrInvalidCredentials.
func (s *UserService) Login(ctx context.Context, email, password string) (domain.Session, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	acc, err := s.repo.FindAccountByEmail(ctx, email)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.hasher.Verify(password, s.dummyHash) // выравниваем время ответа
		return domain.Session{}, domain.ErrInvalidCredentials
	case err != nil:
		return domain.Session{}, err
	}
	if !s.hasher.Verify(password, acc.PasswordHash) {
		return domain.Session{}, domain.ErrInvalidCredentials
	}

	token, exp, err := s.tokens.Issue(acc.User.ID)
	if err != nil {
		return domain.Session{}, err
	}
	return domain.Session{Token: token, ExpiresAt: exp}, nil
}

// Authenticate проверяет токен и возвращает id пользователя. Дополнительно
// убеждается, что пользователь ещё существует: удалённый аккаунт теряет доступ
// сразу, а не по истечении токена.
func (s *UserService) Authenticate(ctx context.Context, token string) (int64, error) {
	id, err := s.tokens.Parse(token)
	if err != nil {
		return 0, err
	}
	if _, err := s.repo.Get(ctx, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, domain.ErrInvalidToken
		}
		return 0, err
	}
	return id, nil
}

func (s *UserService) List(ctx context.Context) ([]domain.User, error) {
	return s.repo.List(ctx)
}

func (s *UserService) Get(ctx context.Context, id int64) (domain.User, error) {
	return s.repo.Get(ctx, id)
}

// Update заменяет данные профиля (имя, email, возраст). Пароль здесь не меняется.
func (s *UserService) Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error) {
	if fields := validateProfile(&d); len(fields) > 0 {
		return domain.User{}, &domain.ValidationError{Fields: fields}
	}
	return s.repo.Update(ctx, id, d)
}

func (s *UserService) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}

// validateProfile проверяет формат, тип и диапазон полей и нормализует значения:
// обрезает пробелы, приводит email к нижнему регистру.
func validateProfile(d *domain.UserData) []domain.FieldError {
	var fields []domain.FieldError

	d.Name = strings.TrimSpace(d.Name)
	if n := utf8.RuneCountInString(d.Name); n < 2 || n > 100 {
		fields = append(fields, domain.FieldError{Field: "name", Message: "must be between 2 and 100 characters"})
	} else if hasNUL(d.Name) {
		fields = append(fields, domain.FieldError{Field: "name", Message: nulMessage})
	}

	d.Email = strings.ToLower(strings.TrimSpace(d.Email))
	if !validEmail(d.Email) {
		fields = append(fields, domain.FieldError{Field: "email", Message: "must be a valid email address (up to 254 characters)"})
	}

	if d.Age != nil && (*d.Age < 1 || *d.Age > 150) {
		fields = append(fields, domain.FieldError{Field: "age", Message: "must be between 1 and 150"})
	}
	return fields
}

// nulMessage: PostgreSQL не умеет хранить символ NUL (\u0000) в тексте и ответил бы
// ошибкой, которая превратилась бы в 500. Отклоняем такой ввод заранее, как ошибку клиента.
const nulMessage = "must not contain the null character (\\u0000)"

func hasNUL(s string) bool { return strings.ContainsRune(s, 0) }

func validEmail(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(s)
	// Address == s отсекает формы вроде "Имя <a@b.c>".
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndex(s, "@")
	return strings.Contains(s[at+1:], ".")
}
