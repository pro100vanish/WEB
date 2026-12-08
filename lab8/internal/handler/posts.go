package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"webapp/internal/domain"
)

// PostService — то, что handler'у нужно от бизнес-логики постов.
type PostService interface {
	Create(ctx context.Context, authorID int64, d domain.PostData) (domain.Post, error)
	List(ctx context.Context, f domain.PostFilter) ([]domain.Post, error)
	Get(ctx context.Context, id int64) (domain.Post, error)
	Update(ctx context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error)
	Delete(ctx context.Context, id, authorID int64) error
	Like(ctx context.Context, postID, userID int64) (domain.Post, error)
	Unlike(ctx context.Context, postID, userID int64) (domain.Post, error)
}

type postsHandler struct {
	svc  PostService
	auth Authenticator
}

type createPostRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type updatePostRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Version — версия, которую клиент прочитал. Указатель нужен, чтобы отличить
	// «не прислали» от нуля.
	Version *int `json:"version"`
}

func (h *postsHandler) register(mux router) {
	mux.HandleFunc("POST /posts", requireAuth(h.auth, h.create))
	mux.HandleFunc("GET /posts", requireAuth(h.auth, h.list))
	mux.HandleFunc("GET /posts/{id}", requireAuth(h.auth, h.get))
	mux.HandleFunc("PUT /posts/{id}", requireAuth(h.auth, h.update))
	mux.HandleFunc("DELETE /posts/{id}", requireAuth(h.auth, h.delete))
	// Лайк — это состояние «поставлен/не поставлен», а не событие: PUT и DELETE
	// идемпотентны, повторный запрос ничего не меняет.
	mux.HandleFunc("PUT /posts/{id}/like", requireAuth(h.auth, h.like))
	mux.HandleFunc("DELETE /posts/{id}/like", requireAuth(h.auth, h.unlike))
}

func (h *postsHandler) create(w http.ResponseWriter, r *http.Request, userID int64) error {
	req, err := decodeJSON[createPostRequest](w, r)
	if err != nil {
		return err
	}
	p, err := h.svc.Create(r.Context(), userID, domain.PostData{Title: req.Title, Body: req.Body})
	if err != nil {
		return mapServiceError(err)
	}
	w.Header().Set("Location", fmt.Sprintf("/posts/%d", p.ID))
	writeJSON(w, http.StatusCreated, p)
	return nil
}

// GET /posts?author_id=&limit=&offset=
func (h *postsHandler) list(w http.ResponseWriter, r *http.Request, _ int64) error {
	f, err := parseListQuery(r)
	if err != nil {
		return err
	}
	posts, err := h.svc.List(r.Context(), f)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, posts)
	return nil
}

func (h *postsHandler) get(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	p, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}

func (h *postsHandler) update(w http.ResponseWriter, r *http.Request, userID int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	req, err := decodeJSON[updatePostRequest](w, r)
	if err != nil {
		return err
	}
	version := 0 // сервис отклонит как «версия обязательна»
	if req.Version != nil {
		version = *req.Version
	}
	p, err := h.svc.Update(r.Context(), id, userID, domain.PostData{Title: req.Title, Body: req.Body}, version)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}

func (h *postsHandler) delete(w http.ResponseWriter, r *http.Request, userID int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := h.svc.Delete(r.Context(), id, userID); err != nil {
		return mapServiceError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *postsHandler) like(w http.ResponseWriter, r *http.Request, userID int64) error {
	return h.setLike(w, r, userID, h.svc.Like)
}

func (h *postsHandler) unlike(w http.ResponseWriter, r *http.Request, userID int64) error {
	return h.setLike(w, r, userID, h.svc.Unlike)
}

func (h *postsHandler) setLike(w http.ResponseWriter, r *http.Request, userID int64,
	op func(ctx context.Context, postID, userID int64) (domain.Post, error)) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	p, err := op(r.Context(), id, userID)
	if err != nil {
		return mapServiceError(err)
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}

// parseListQuery разбирает author_id, limit и offset. Допустимые диапазоны проверяет
// сервис; здесь только формат (число или не число).
func parseListQuery(r *http.Request) (domain.PostFilter, error) {
	var (
		f      domain.PostFilter
		fields []fieldError
	)
	// r.URL.Query() молча выбрасывает пары, которые не удалось разобрать (например, с ";"),
	// и фильтр бы просто не применился. Некорректную строку запроса отклоняем явно.
	q, qerr := url.ParseQuery(r.URL.RawQuery)
	if qerr != nil {
		fields = append(fields, fieldError{Field: "query", Message: "malformed query string"})
	}
	parse := func(name string) (int64, bool) {
		raw := q.Get(name)
		if raw == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			fields = append(fields, fieldError{Field: name, Message: "must be an integer"})
			return 0, false
		}
		return n, true
	}

	if n, ok := parse("author_id"); ok {
		if n < 1 {
			fields = append(fields, fieldError{Field: "author_id", Message: "must be a positive integer"})
		}
		f.AuthorID = &n
	}
	if n, ok := parse("limit"); ok {
		f.Limit = clampInt(n)
	}
	if n, ok := parse("offset"); ok {
		f.Offset = clampInt(n)
	}

	if len(fields) > 0 {
		return f, errValidation(fields)
	}
	return f, nil
}

// clampInt безопасно сужает int64 до int. Огромные значения всё равно будут
// отклонены сервисом как выходящие за допустимый диапазон.
func clampInt(n int64) int {
	const limit = 1 << 30
	switch {
	case n > limit:
		return limit
	case n < -limit:
		return -limit
	}
	return int(n)
}
