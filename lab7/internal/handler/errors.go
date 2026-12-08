package handler

import (
	"errors"
	"log/slog"
	"net/http"
)

// fieldError описывает проблему с конкретным полем запроса.
type fieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// apiError — единый формат ошибки для всего API:
//
//	{"error": {"code": "validation_failed", "message": "...", "details": [...]}}
//
// Поле code стабильно и предназначено для программ, message — для людей.
type apiError struct {
	Status  int          `json:"-"`
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Details []fieldError `json:"details,omitempty"`
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func errBadRequest(code, msg string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: code, Message: msg}
}

func errValidation(details []fieldError) *apiError {
	return &apiError{
		Status:  http.StatusBadRequest,
		Code:    "validation_failed",
		Message: "request validation failed",
		Details: details,
	}
}

func errUnauthorized(code, msg string) *apiError {
	return &apiError{Status: http.StatusUnauthorized, Code: code, Message: msg}
}

func errForbidden(code, msg string) *apiError {
	return &apiError{Status: http.StatusForbidden, Code: code, Message: msg}
}

func errNotFound(code, msg string) *apiError {
	return &apiError{Status: http.StatusNotFound, Code: code, Message: msg}
}

func errConflict(code, msg string) *apiError {
	return &apiError{Status: http.StatusConflict, Code: code, Message: msg}
}

// errInternal не раскрывает клиенту внутренние подробности:
// настоящая причина пишется только в лог.
func errInternal() *apiError {
	return &apiError{
		Status:  http.StatusInternalServerError,
		Code:    "internal_error",
		Message: "internal server error",
	}
}

func writeAPIError(w http.ResponseWriter, e *apiError) {
	if e.Status == http.StatusUnauthorized {
		// По стандарту ответ 401 сообщает, какую схему аутентификации ждёт сервер.
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeJSON(w, e.Status, map[string]any{"error": e})
}

// wrap превращает обработчик, возвращающий error, в обычный http.HandlerFunc.
// *apiError уходит клиенту как есть, любая другая ошибка логируется и
// превращается в 500.
func wrap(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var ae *apiError
		if !errors.As(err, &ae) {
			slog.Error("unhandled error", "method", r.Method, "path", r.URL.Path, "err", err)
			ae = errInternal()
		}
		writeAPIError(w, ae)
	}
}
