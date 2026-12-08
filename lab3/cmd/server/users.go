package main

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// User — сущность, вокруг которой строится API.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Age       *int      `json:"age,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// userInput — тело запросов POST и PUT.
type userInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Age   *int   `json:"age"` // необязательное поле
}

var (
	errUserNotFound = errors.New("user not found")
	errEmailTaken   = errors.New("email already taken")
)

// userStore — хранилище в памяти. В ЛР 4 оно уйдёт за интерфейс Repository,
// а в ЛР 6 его заменит PostgreSQL.
type userStore struct {
	mu     sync.RWMutex
	nextID int64
	items  map[int64]User
	emails map[string]int64 // email (в нижнем регистре) -> id владельца
}

func newUserStore() *userStore {
	return &userStore{nextID: 1, items: make(map[int64]User), emails: make(map[string]int64)}
}

func (s *userStore) create(in userInput) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, taken := s.emails[in.Email]; taken {
		return User{}, errEmailTaken
	}
	u := User{ID: s.nextID, Name: in.Name, Email: in.Email, Age: in.Age, CreatedAt: time.Now().UTC()}
	s.items[u.ID] = u
	s.emails[u.Email] = u.ID
	s.nextID++
	return u, nil
}

func (s *userStore) list() []User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]User, 0, len(s.items))
	for _, u := range s.items {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *userStore) get(id int64) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.items[id]
	if !ok {
		return User{}, errUserNotFound
	}
	return u, nil
}

func (s *userStore) update(id int64, in userInput) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.items[id]
	if !ok {
		return User{}, errUserNotFound
	}
	// Бизнес-правило: email уникален; свой собственный email оставить можно.
	if owner, taken := s.emails[in.Email]; taken && owner != id {
		return User{}, errEmailTaken
	}
	delete(s.emails, u.Email)
	u.Name, u.Email, u.Age = in.Name, in.Email, in.Age
	s.items[id] = u
	s.emails[u.Email] = id
	return u, nil
}

func (s *userStore) delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.items[id]
	if !ok {
		return errUserNotFound
	}
	delete(s.emails, u.Email)
	delete(s.items, id)
	return nil
}

type usersAPI struct {
	store *userStore
}

func (a *usersAPI) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /users", wrap(a.create))
	mux.HandleFunc("GET /users", wrap(a.list))
	mux.HandleFunc("GET /users/{id}", wrap(a.get))
	mux.HandleFunc("PUT /users/{id}", wrap(a.update))
	mux.HandleFunc("DELETE /users/{id}", wrap(a.delete))
}

// POST /users -> 201 Created + Location; 400 при невалидных данных;
// 409 Conflict, если email уже занят.
func (a *usersAPI) create(w http.ResponseWriter, r *http.Request) error {
	in, err := decodeUser(w, r)
	if err != nil {
		return err
	}
	u, err := a.store.create(in)
	if err != nil {
		return mapStoreError(err)
	}
	w.Header().Set("Location", fmt.Sprintf("/users/%d", u.ID))
	writeJSON(w, http.StatusCreated, u)
	return nil
}

func (a *usersAPI) list(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, a.store.list())
	return nil
}

func (a *usersAPI) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	u, err := a.store.get(id)
	if err != nil {
		return mapStoreError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (a *usersAPI) update(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	in, err := decodeUser(w, r)
	if err != nil {
		return err
	}
	u, err := a.store.update(id, in)
	if err != nil {
		return mapStoreError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (a *usersAPI) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.store.delete(id); err != nil {
		return mapStoreError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// pathID разбирает {id} из пути.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errBadRequest("invalid_id", "id must be a positive integer")
	}
	return id, nil
}

// mapStoreError переводит ошибки хранилища в ошибки API. Всё неизвестное
// возвращается как есть и в wrap превратится в 500.
func mapStoreError(err error) error {
	switch {
	case errors.Is(err, errUserNotFound):
		return errNotFound("user_not_found", "user not found")
	case errors.Is(err, errEmailTaken):
		return errConflict("email_taken", "a user with this email already exists")
	default:
		return err
	}
}
