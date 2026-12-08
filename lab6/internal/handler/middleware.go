package handler

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// recorder запоминает код ответа и умеет заменять текстовые 404/405 от
// http.ServeMux на JSON в общем формате ошибок.
type recorder struct {
	http.ResponseWriter
	status  int
	wrote   bool
	rewrite bool
}

func (r *recorder) WriteHeader(code int) {
	if r.wrote {
		return
	}
	r.wrote = true
	r.status = code

	isMuxText := strings.HasPrefix(r.Header().Get("Content-Type"), "text/plain")
	if isMuxText && (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) {
		r.rewrite = true
		r.Header().Set("Content-Type", "application/json; charset=utf-8")
		r.ResponseWriter.WriteHeader(code)
		e := &apiError{Status: code, Code: "not_found", Message: "route not found"}
		if code == http.StatusMethodNotAllowed {
			e.Code, e.Message = "method_not_allowed", "method not allowed for this route"
		}
		writeJSON2(r.ResponseWriter, e)
		return
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	if r.rewrite {
		return len(b), nil // текстовое тело mux уже заменено на JSON
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// writeJSON2 пишет тело ошибки в уже отправленный заголовок.
func writeJSON2(w http.ResponseWriter, e *apiError) {
	_, _ = w.Write([]byte(`{"error":{"code":"` + e.Code + `","message":"` + e.Message + `"}}` + "\n"))
}

// logging пишет по одной строке на запрос: метод, путь, статус, длительность.
func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		level := slog.LevelInfo
		switch {
		case rec.status >= 500:
			level = slog.LevelError
		case rec.status >= 400:
			level = slog.LevelWarn
		}
		slog.Log(r.Context(), level, "request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

// recoverer ловит panic в обработчиках: сервер не падает, клиент получает 500,
// а стек вызовов попадает в лог.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic recovered",
					"method", r.Method, "path", r.URL.Path,
					"panic", v, "stack", string(debug.Stack()))
				if rec, ok := w.(*recorder); ok && rec.wrote {
					return // ответ уже начат, исправить статус нельзя
				}
				writeAPIError(w, errInternal())
			}
		}()
		next.ServeHTTP(w, r)
	})
}
