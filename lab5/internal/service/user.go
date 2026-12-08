// Package service содержит бизнес-логику. Он знает о предметной области, но
// ничего не знает ни про HTTP, ни про конкретную базу данных.
package service

import (
	"context"
	"net/mail"
	"strings"
	"unicode/utf8"

	"webapp/internal/domain"
)

// UserRepository — то, что сервису нужно от хранилища. Интерфейс объявлен
// здесь, у потребителя, поэтому реализации (память, PostgreSQL) подключаются
// снаружи, а в тестах подменяются заглушками.
type UserRepository interface {
	Create(ctx context.Context, d domain.UserData) (domain.User, error)
	List(ctx context.Context) ([]domain.User, error)
	Get(ctx context.Context, id int64) (domain.User, error)
	Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error)
	Delete(ctx context.Context, id int64) error
}

type UserService struct {
	repo UserRepository
}

// NewUserService — внедрение зависимости через конструктор (Dependency Injection).
func NewUserService(repo UserRepository) *UserService {
	return &UserService{repo: repo}
}

func (s *UserService) Create(ctx context.Context, d domain.UserData) (domain.User, error) {
	if err := validate(&d); err != nil {
		return domain.User{}, err
	}
	return s.repo.Create(ctx, d) // уникальность email проверяет хранилище
}

func (s *UserService) List(ctx context.Context) ([]domain.User, error) {
	return s.repo.List(ctx)
}

func (s *UserService) Get(ctx context.Context, id int64) (domain.User, error) {
	return s.repo.Get(ctx, id)
}

func (s *UserService) Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error) {
	if err := validate(&d); err != nil {
		return domain.User{}, err
	}
	return s.repo.Update(ctx, id, d)
}

func (s *UserService) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}

// validate проверяет формат, тип и диапазон полей и нормализует значения:
// обрезает пробелы, приводит email к нижнему регистру.
func validate(d *domain.UserData) error {
	var fields []domain.FieldError

	d.Name = strings.TrimSpace(d.Name)
	if n := utf8.RuneCountInString(d.Name); n < 2 || n > 100 {
		fields = append(fields, domain.FieldError{Field: "name", Message: "must be between 2 and 100 characters"})
	}

	d.Email = strings.ToLower(strings.TrimSpace(d.Email))
	if !validEmail(d.Email) {
		fields = append(fields, domain.FieldError{Field: "email", Message: "must be a valid email address (up to 254 characters)"})
	}

	if d.Age != nil && (*d.Age < 1 || *d.Age > 150) {
		fields = append(fields, domain.FieldError{Field: "age", Message: "must be between 1 and 150"})
	}

	if len(fields) > 0 {
		return &domain.ValidationError{Fields: fields}
	}
	return nil
}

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
