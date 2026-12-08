package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"webapp/internal/domain"
)

const maxBodyBytes = 1 << 20 // 1 МиБ

// userRequest — тело запросов POST и PUT. Это транспортная структура:
// формат JSON — забота слоя handler, а не предметной области.
type userRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Age   *int   `json:"age"`
}

// decodeUserRequest читает JSON-тело. Проверка значений полей — дело сервиса;
// здесь только разбор формата.
func decodeUserRequest(w http.ResponseWriter, r *http.Request) (domain.UserData, error) {
	var req userRequest

	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields() // опечатка в имени поля — ошибка, а не молчаливая потеря данных

	if err := dec.Decode(&req); err != nil {
		return domain.UserData{}, decodeError(err)
	}
	// После объекта не должно быть ничего лишнего.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return domain.UserData{}, errBadRequest("invalid_json", "body must contain a single JSON object")
	}
	return domain.UserData{Name: req.Name, Email: req.Email, Age: req.Age}, nil
}

// decodeError переводит ошибки encoding/json в понятные ответы API.
func decodeError(err error) *apiError {
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		tooLarge  *http.MaxBytesError
	)
	switch {
	case errors.Is(err, io.EOF):
		return errBadRequest("empty_body", "request body is empty")
	case errors.As(err, &tooLarge):
		return &apiError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: "request body is too large"}
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return errBadRequest("invalid_json", "request body is not valid JSON")
	case errors.As(err, &typeErr):
		return errValidation([]fieldError{{Field: typeErr.Field, Message: "must be of type " + typeErr.Type.String()}})
	case strings.HasPrefix(err.Error(), "json: unknown field"):
		return errBadRequest("unknown_field", strings.TrimPrefix(err.Error(), "json: "))
	default:
		return errBadRequest("invalid_body", "cannot read request body")
	}
}
