package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// User — сущность, вокруг которой строится API.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

// userInput — тело запросов POST и PUT.
type userInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// userStore — хранилище в памяти. В ЛР 4 оно уйдёт за интерфейс Repository,
// а в ЛР 6 его заменит PostgreSQL.
type userStore struct {
	mu     sync.RWMutex
	nextID int64
	items  map[int64]User
}

func newUserStore() *userStore {
	return &userStore{nextID: 1, items: make(map[int64]User)}
}

func (s *userStore) create(in userInput) User {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := User{ID: s.nextID, Name: in.Name, Email: in.Email, CreatedAt: time.Now().UTC()}
	s.items[u.ID] = u
	s.nextID++
	return u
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

func (s *userStore) get(id int64) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.items[id]
	return u, ok
}

func (s *userStore) update(id int64, in userInput) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.items[id]
	if !ok {
		return User{}, false
	}
	u.Name, u.Email = in.Name, in.Email
	s.items[id] = u
	return u, true
}

func (s *userStore) delete(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.items[id]
	delete(s.items, id)
	return ok
}

type usersAPI struct {
	store *userStore
}

func (a *usersAPI) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /users", a.create)
	mux.HandleFunc("GET /users", a.list)
	mux.HandleFunc("GET /users/{id}", a.get)
	mux.HandleFunc("PUT /users/{id}", a.update)
	mux.HandleFunc("DELETE /users/{id}", a.delete)
}

// POST /users -> 201 Created + заголовок Location.
func (a *usersAPI) create(w http.ResponseWriter, r *http.Request) {
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	u := a.store.create(in)
	w.Header().Set("Location", fmt.Sprintf("/users/%d", u.ID))
	writeJSON(w, http.StatusCreated, u)
}

// GET /users -> 200 OK.
func (a *usersAPI) list(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.store.list())
}

// GET /users/{id} -> 200 OK или 404 Not Found.
func (a *usersAPI) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, found := a.store.get(id)
	if !found {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// PUT /users/{id} — полная замена ресурса. 200 OK или 404 Not Found.
func (a *usersAPI) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	u, found := a.store.update(id, in)
	if !found {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// DELETE /users/{id} -> 204 No Content (тела нет) или 404 Not Found.
func (a *usersAPI) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !a.store.delete(id) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pathID разбирает {id} из пути; при ошибке сам отвечает 400.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "id must be a positive integer")
		return 0, false
	}
	return id, true
}

// readInput читает JSON-тело; при ошибке сам отвечает 400.
// Глубокая валидация появится в ЛР 3, пока проверяем только обязательные поля.
func readInput(w http.ResponseWriter, r *http.Request) (userInput, bool) {
	var in userInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return in, false
	}
	in.Name, in.Email = strings.TrimSpace(in.Name), strings.TrimSpace(in.Email)
	if in.Name == "" || in.Email == "" {
		writeError(w, http.StatusBadRequest, "name and email are required")
		return in, false
	}
	return in, true
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
