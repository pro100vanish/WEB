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

var (
	ErrNotFound   = errors.New("not found")
	ErrEmailTaken = errors.New("email already taken")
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
