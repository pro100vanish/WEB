// Package domain содержит сущности и ошибки предметной области.
// Он ни от чего не зависит: ни от HTTP, ни от базы данных.
package domain

import (
	"errors"
	"time"
)

// User — пользователь.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Age       *int      `json:"age,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// UserData — изменяемые поля пользователя (для создания и замены).
type UserData struct {
	Name  string
	Email string
	Age   *int
}

// RegisterData — данные для регистрации.
type RegisterData struct {
	Name     string
	Email    string
	Password string
	Age      *int
}

// Account — пользователь вместе с хешем пароля. Хеш нужен только для входа
// и намеренно не входит в User, чтобы он не попал в ответ API.
type Account struct {
	User         User
	PasswordHash string
}

// Session — результат успешного входа.
type Session struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

var (
	ErrNotFound   = errors.New("not found")
	ErrEmailTaken = errors.New("email already taken")

	// ErrInvalidCredentials намеренно одна для «нет такого email» и «неверный
	// пароль»: ответ не должен подсказывать, зарегистрирован ли адрес.
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid token")
	ErrTokenExpired       = errors.New("token expired")
)

// FieldError — проблема с конкретным полем.
type FieldError struct {
	Field   string
	Message string
}

// ValidationError возвращается сервисом, когда данные не прошли проверку.
type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string { return "validation failed" }
