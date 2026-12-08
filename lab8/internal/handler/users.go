package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"webapp/internal/domain"
)

// UserService — то, что handler'у нужно от бизнес-логики. Интерфейс объявлен
// у потребителя: в тестах вместо настоящего сервиса подставляется mock.
type UserService interface {
	Register(ctx context.Context, r domain.RegisterData) (domain.User, error)
	Login(ctx context.Context, email, password string) (domain.Session, error)
	Authenticate(ctx context.Context, token string) (int64, error)

	List(ctx context.Context) ([]domain.User, error)
	Get(ctx context.Context, id int64) (domain.User, error)
	Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error)
	Delete(ctx context.Context, id int64) error
}

type usersHandler struct {
	svc UserService
}

// publicUser — то, что видят ДРУГИЕ пользователи. Email и возраст принадлежат только
// владельцу и отдаются через /me: иначе любой зарегистрированный мог бы собрать почтовые
// адреса всех остальных (избыточное раскрытие данных, OWASP API3).
type publicUser struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

func toPublic(u domain.User) publicUser {
	return publicUser{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt}
}

func (h *usersHandler) register(mux router) {
	// публичные
	mux.HandleFunc("POST /auth/register", wrap(h.registerUser))
	mux.HandleFunc("POST /auth/login", wrap(h.login))

	// требуют токен
	mux.HandleFunc("GET /me", requireAuth(h.svc, h.me))
	mux.HandleFunc("PUT /me", requireAuth(h.svc, h.updateMe))
	mux.HandleFunc("DELETE /me", requireAuth(h.svc, h.deleteMe))
	mux.HandleFunc("GET /users", requireAuth(h.svc, h.list))
	mux.HandleFunc("GET /users/{id}", requireAuth(h.svc, h.get))
}

// Authenticator проверяет токен и возвращает id пользователя.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (int64, error)
}

// requireAuth оборачивает обработчик проверкой токена. Идентификатор текущего
// пользователя берётся ТОЛЬКО из проверенного токена, а не из тела запроса и не из URL:
// клиент не может выдать себя за другого.
func requireAuth(a Authenticator, fn func(w http.ResponseWriter, r *http.Request, userID int64) error) http.HandlerFunc {
	return wrap(func(w http.ResponseWriter, r *http.Request) error {
		token, ok := bearerToken(r)
		if !ok {
			return errUnauthorized("missing_token", "authentication required: send 'Authorization: Bearer <token>'")
		}
		id, err := a.Authenticate(r.Context(), token)
		if err != nil {
			return mapServiceError(err)
		}
		return fn(w, r, id)
	})
}

// bearerToken достаёт токен из заголовка "Authorization: Bearer <token>".
func bearerToken(r *http.Request) (string, bool) {
	const prefix = "bearer "
	v := r.Header.Get("Authorization")
	if len(v) <= len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(v[len(prefix):])
	return token, token != ""
}

// POST /auth/register -> 201 Created + Location.
func (h *usersHandler) registerUser(w http.ResponseWriter, r *http.Request) error {
	req, err := decodeJSON[registerRequest](w, r)
	if err != nil {
		return err
	}
	u, err := h.svc.Register(r.Context(), domain.RegisterData{
		Name: req.Name, Email: req.Email, Password: req.Password, Age: req.Age,
	})
	if err != nil {
		return mapServiceError(err)
	}
	w.Header().Set("Location", fmt.Sprintf("/users/%d", u.ID))
	writeJSON(w, http.StatusCreated, u)
	return nil
}

// POST /auth/login -> 200 + токен; 401 при неверных данных.
func (h *usersHandler) login(w http.ResponseWriter, r *http.Request) error {
	req, err := decodeJSON[loginRequest](w, r)
	if err != nil {
		return err
	}
	s, err := h.svc.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, s)
	return nil
}

func (h *usersHandler) me(w http.ResponseWriter, r *http.Request, userID int64) error {
	u, err := h.svc.Get(r.Context(), userID)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

// PUT /me — полная замена профиля (имя, email, возраст) текущего пользователя.
func (h *usersHandler) updateMe(w http.ResponseWriter, r *http.Request, userID int64) error {
	req, err := decodeJSON[profileRequest](w, r)
	if err != nil {
		return err
	}
	u, err := h.svc.Update(r.Context(), userID, domain.UserData{Name: req.Name, Email: req.Email, Age: req.Age})
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (h *usersHandler) deleteMe(w http.ResponseWriter, r *http.Request, userID int64) error {
	if err := h.svc.Delete(r.Context(), userID); err != nil {
		return mapServiceError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *usersHandler) list(w http.ResponseWriter, r *http.Request, _ int64) error {
	users, err := h.svc.List(r.Context())
	if err != nil {
		return mapServiceError(err)
	}
	out := make([]publicUser, len(users)) // не nil: пустой список должен быть [], а не null
	for i, u := range users {
		out[i] = toPublic(u)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (h *usersHandler) get(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	u, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, toPublic(u))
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
	case errors.Is(err, domain.ErrPostNotFound):
		return errNotFound("post_not_found", "post not found")
	case errors.Is(err, domain.ErrForbidden):
		return errForbidden("forbidden", "you can change only your own posts")
	case errors.Is(err, domain.ErrVersionConflict):
		return errConflict("version_conflict", "the post was changed by someone else: reload it and apply your edit again")
	case errors.Is(err, domain.ErrEmailTaken):
		return errConflict("email_taken", "a user with this email already exists")
	case errors.Is(err, domain.ErrInvalidCredentials):
		return errUnauthorized("invalid_credentials", "invalid email or password")
	case errors.Is(err, domain.ErrTokenExpired):
		return errUnauthorized("token_expired", "token has expired, log in again")
	case errors.Is(err, domain.ErrInvalidToken):
		return errUnauthorized("invalid_token", "token is invalid")
	default:
		return err
	}
}
