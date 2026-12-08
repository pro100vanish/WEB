// Package handler — HTTP-слой: маршруты, разбор запросов, формирование ответов.
package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
)

// New собирает все маршруты и middleware в один http.Handler.
// Если posts равен nil, маршруты /posts не регистрируются.
func New(users UserService, posts PostService) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", healthHandler)
	mux.HandleFunc("/echo", echoHandler)
	(&usersHandler{svc: users}).register(mux)
	if posts != nil {
		(&postsHandler{svc: posts, auth: users}).register(mux)
	}
	registerDocs(mux)
	return logging(recoverer(mux))
}

// healthHandler — проверка живости сервиса (её же использует Docker healthcheck).
func healthHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// echoHandler возвращает всё, что сервер узнал о запросе: метод, путь,
// query-параметры, заголовки и тело. Нужен для разбора структуры HTTP.
func echoHandler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		writeAPIError(w, errBadRequest("invalid_body", "cannot read body"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"method":     r.Method,
		"path":       r.URL.Path,
		"query":      r.URL.Query(),
		"proto":      r.Proto,
		"host":       r.Host,
		"remoteAddr": r.RemoteAddr,
		"headers":    r.Header,
		"body":       string(body),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // иначе "<token>" в сообщениях превращается в "\u003ctoken\u003e"
	if err := enc.Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}
