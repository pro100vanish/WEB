// Package auth содержит криптографические примитивы аутентификации:
// хеширование паролей и подписанные токены (JWT).
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

const (
	// DefaultIterations — рекомендация OWASP для PBKDF2-HMAC-SHA256.
	DefaultIterations = 600_000
	maxIterations     = 10_000_000 // защита от подделанного хеша с гигантским числом итераций
	saltLen           = 16
	keyLen            = 32
	scheme            = "pbkdf2-sha256"
)

// PBKDF2Hasher хеширует пароли PBKDF2-HMAC-SHA256 из стандартной библиотеки Go.
//
// Для production чаще выбирают bcrypt или argon2id (пакет golang.org/x/crypto);
// благодаря интерфейсу service.PasswordHasher алгоритм меняется в одном месте.
type PBKDF2Hasher struct {
	Iterations int
}

func NewPBKDF2Hasher() *PBKDF2Hasher {
	return &PBKDF2Hasher{Iterations: DefaultIterations}
}

// Hash возвращает строку вида "pbkdf2-sha256$<итерации>$<соль>$<хеш>".
// Соль случайна, поэтому один и тот же пароль каждый раз даёт разный результат.
func (h *PBKDF2Hasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, h.Iterations, keyLen)
	if err != nil {
		return "", fmt.Errorf("derive key: %w", err)
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", scheme, h.Iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// Verify проверяет пароль по сохранённому хешу. Параметры (итерации, соль)
// берутся из самого хеша, поэтому старые хеши работают после смены настроек.
// Любой испорченный хеш просто даёт false.
func (h *PBKDF2Hasher) Verify(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != scheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 || iter > maxIterations {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil || len(salt) < saltLen {
		return false
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	// Сравнение за постоянное время: не раскрывает, сколько байт совпало.
	return subtle.ConstantTimeCompare(got, want) == 1
}
