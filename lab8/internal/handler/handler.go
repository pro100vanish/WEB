// Package handler — HTTP-слой: маршруты, разбор запросов, формирование ответов.
package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
)

// router — то, что нужно register-функциям от мультиплексора. Благодаря интерфейсу
// тест может записать все зарегистрированные маршруты и проверить каждый из них.
type router interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// recordingRouter передаёт маршруты в ServeMux и запоминает их шаблоны.
type recordingRouter struct {
	mux      *http.ServeMux
	patterns []string
}

func (r *recordingRouter) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.mux.HandleFunc(pattern, h)
}

// buildRoutes регистрирует все маршруты и возвращает их шаблоны ("GET /posts/{id}", ...).
func buildRoutes(users UserService, posts PostService) (*http.ServeMux, []string) {
	rt := &recordingRouter{mux: http.NewServeMux()}
	rt.HandleFunc("GET /health", healthHandler)
	rt.HandleFunc("/echo", echoHandler)
	(&usersHandler{svc: users}).register(rt)
	if posts != nil {
		(&postsHandler{svc: posts, auth: users}).register(rt)
	}
	registerDocs(rt)
	return rt.mux, rt.patterns
}

// New собирает все маршруты и middleware в один http.Handler.
// Если posts равен nil, маршруты /posts не регистрируются.
//
// Порядок оборачивания (снаружи внутрь): логирование → восстановление после panic →
// CORS → защитные заголовки → маршруты.
func New(users UserService, posts PostService, opts ...Option) http.Handler {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	mux, _ := buildRoutes(users, posts)

	var h http.Handler = securityHeaders(mux)
	if len(o.corsOrigins) > 0 {
		h = cors(o.corsOrigins)(h)
	}
	return logging(recoverer(h))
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
