package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"webapp/internal/domain"
)

// UserService — то, что handler'у нужно от бизнес-логики. Интерфейс объявлен
// у потребителя: в тестах (ЛР 5) вместо настоящего сервиса подставляется mock.
type UserService interface {
	Create(ctx context.Context, d domain.UserData) (domain.User, error)
	List(ctx context.Context) ([]domain.User, error)
	Get(ctx context.Context, id int64) (domain.User, error)
	Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error)
	Delete(ctx context.Context, id int64) error
}

type usersHandler struct {
	svc UserService
}

func (h *usersHandler) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /users", wrap(h.create))
	mux.HandleFunc("GET /users", wrap(h.list))
	mux.HandleFunc("GET /users/{id}", wrap(h.get))
	mux.HandleFunc("PUT /users/{id}", wrap(h.update))
	mux.HandleFunc("DELETE /users/{id}", wrap(h.delete))
}

func (h *usersHandler) create(w http.ResponseWriter, r *http.Request) error {
	d, err := decodeUserRequest(w, r)
	if err != nil {
		return err
	}
	u, err := h.svc.Create(r.Context(), d)
	if err != nil {
		return mapServiceError(err)
	}
	w.Header().Set("Location", fmt.Sprintf("/users/%d", u.ID))
	writeJSON(w, http.StatusCreated, u)
	return nil
}

func (h *usersHandler) list(w http.ResponseWriter, r *http.Request) error {
	users, err := h.svc.List(r.Context())
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, users)
	return nil
}

func (h *usersHandler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	u, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (h *usersHandler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	d, err := decodeUserRequest(w, r)
	if err != nil {
		return err
	}
	u, err := h.svc.Update(r.Context(), id, d)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (h *usersHandler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		return mapServiceError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errBadRequest("invalid_id", "id must be a positive integer")
	}
	return id, nil
}

// mapServiceError переводит ошибки предметной области в HTTP-ошибки.
// Неизвестные ошибки возвращаются как есть и в wrap превращаются в 500.
func mapServiceError(err error) error {
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		details := make([]fieldError, len(ve.Fields))
		for i, f := range ve.Fields {
			details[i] = fieldError{Field: f.Field, Message: f.Message}
		}
		return errValidation(details)
	case errors.Is(err, domain.ErrNotFound):
		return errNotFound("user_not_found", "user not found")
	case errors.Is(err, domain.ErrEmailTaken):
		return errConflict("email_taken", "a user with this email already exists")
	default:
		return err
	}
}
