// Package repository содержит реализации хранилища пользователей.
package repository

import (
	"context"
	"sort"
	"sync"
	"time"

	"webapp/internal/domain"
)

// MemoryUserRepository хранит данные в памяти процесса. Удобен для
// локального запуска без базы и для тестов.
type MemoryUserRepository struct {
	mu     sync.RWMutex
	nextID int64
	items  map[int64]domain.User
	hashes map[int64]string // id -> хеш пароля
	emails map[string]int64 // email -> id владельца

	onDelete []func(userID int64) // вызываются после удаления пользователя
}

func NewMemoryUserRepository() *MemoryUserRepository {
	return &MemoryUserRepository{
		nextID: 1,
		items:  make(map[int64]domain.User),
		hashes: make(map[int64]string),
		emails: make(map[string]int64),
	}
}

func (r *MemoryUserRepository) Create(_ context.Context, d domain.UserData, passwordHash string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.emails[d.Email]; taken {
		return domain.User{}, domain.ErrEmailTaken
	}
	u := domain.User{ID: r.nextID, Name: d.Name, Email: d.Email, Age: d.Age, CreatedAt: time.Now().UTC()}
	r.items[u.ID] = u
	r.hashes[u.ID] = passwordHash
	r.emails[u.Email] = u.ID
	r.nextID++
	return u, nil
}

func (r *MemoryUserRepository) FindAccountByEmail(_ context.Context, email string) (domain.Account, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.emails[email]
	if !ok {
		return domain.Account{}, domain.ErrNotFound
	}
	return domain.Account{User: r.items[id], PasswordHash: r.hashes[id]}, nil
}

func (r *MemoryUserRepository) List(_ context.Context) ([]domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.User, 0, len(r.items))
	for _, u := range r.items {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *MemoryUserRepository) Get(_ context.Context, id int64) (domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	u, ok := r.items[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (r *MemoryUserRepository) Update(_ context.Context, id int64, d domain.UserData) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.items[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	// email уникален; свой собственный оставить можно.
	if owner, taken := r.emails[d.Email]; taken && owner != id {
		return domain.User{}, domain.ErrEmailTaken
	}
	delete(r.emails, u.Email)
	u.Name, u.Email, u.Age = d.Name, d.Email, d.Age
	r.items[id] = u
	r.emails[u.Email] = id
	return u, nil
}

// OnDelete регистрирует функцию, которая вызывается после удаления пользователя
// (так посты и лайки удаляются вместе с ним, как ON DELETE CASCADE в PostgreSQL).
// Регистрировать нужно до начала работы, при сборке приложения.
func (r *MemoryUserRepository) OnDelete(fn func(userID int64)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onDelete = append(r.onDelete, fn)
}

func (r *MemoryUserRepository) Delete(_ context.Context, id int64) error {
	r.mu.Lock()
	u, ok := r.items[id]
	if !ok {
		r.mu.Unlock()
		return domain.ErrNotFound
	}
	delete(r.emails, u.Email)
	delete(r.hashes, id)
	delete(r.items, id)
	hooks := append([]func(int64){}, r.onDelete...)
	r.mu.Unlock()

	// Хуки вызываем без блокировки пользователей: они берут свои блокировки.
	for _, fn := range hooks {
		fn(id)
	}
	return nil
}
