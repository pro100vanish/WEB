package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"
)

const maxBodyBytes = 1 << 20 // 1 МиБ

// decodeUser читает JSON-тело и проверяет его. Возвращает *apiError, который
// клиент увидит как есть.
func decodeUser(w http.ResponseWriter, r *http.Request) (userInput, error) {
	var in userInput

	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields() // опечатка в имени поля — ошибка, а не молчаливая потеря данных

	if err := dec.Decode(&in); err != nil {
		return in, decodeError(err)
	}
	// После объекта не должно быть ничего лишнего.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return in, errBadRequest("invalid_json", "body must contain a single JSON object")
	}

	if details := validateUser(&in); len(details) > 0 {
		return in, errValidation(details)
	}
	return in, nil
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

// validateUser проверяет формат, тип и диапазон полей и заодно нормализует
// значения: обрезает пробелы, приводит email к нижнему регистру.
func validateUser(in *userInput) []fieldError {
	var errs []fieldError

	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		errs = append(errs, fieldError{"name", "must be between 2 and 100 characters"})
	}

	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !validEmail(in.Email) {
		errs = append(errs, fieldError{"email", "must be a valid email address (up to 254 characters)"})
	}

	if in.Age != nil && (*in.Age < 1 || *in.Age > 150) {
		errs = append(errs, fieldError{"age", "must be between 1 and 150"})
	}
	return errs
}

func validEmail(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(s)
	// Address == s отсекает формы вроде "Имя <a@b.c>".
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndex(s, "@")
	return strings.Contains(s[at+1:], ".")
}
