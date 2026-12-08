package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"webapp/internal/domain"
)

// stubService — mock бизнес-логики. Возвращает заранее заданный результат и
// запоминает, с какими аргументами его вызвали.
type stubService struct {
	user      domain.User
	users     []domain.User
	err       error
	panicWith any

	gotID   int64
	gotData domain.UserData
	calls   int
}

func (s *stubService) hit() {
	s.calls++
	if s.panicWith != nil {
		panic(s.panicWith)
	}
}

func (s *stubService) Create(_ context.Context, d domain.UserData) (domain.User, error) {
	s.hit()
	s.gotData = d
	return s.user, s.err
}

func (s *stubService) List(context.Context) ([]domain.User, error) {
	s.hit()
	return s.users, s.err
}

func (s *stubService) Get(_ context.Context, id int64) (domain.User, error) {
	s.hit()
	s.gotID = id
	return s.user, s.err
}

func (s *stubService) Update(_ context.Context, id int64, d domain.UserData) (domain.User, error) {
	s.hit()
	s.gotID, s.gotData = id, d
	return s.user, s.err
}

func (s *stubService) Delete(_ context.Context, id int64) error {
	s.hit()
	s.gotID = id
	return s.err
}

func request(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type errBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"details"`
	} `json:"error"`
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) errBody {
	t.Helper()
	var e errBody
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("response is not an error JSON: %q (%v)", rec.Body.String(), err)
	}
	return e
}

func TestErrorMapping(t *testing.T) {
	validation := &domain.ValidationError{Fields: []domain.FieldError{{Field: "email", Message: "bad"}}}

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", domain.ErrNotFound, http.StatusNotFound, "user_not_found"},
		{"email taken", domain.ErrEmailTaken, http.StatusConflict, "email_taken"},
		{"validation", validation, http.StatusBadRequest, "validation_failed"},
		{"wrapped not found", errors.Join(errors.New("ctx"), domain.ErrNotFound), http.StatusNotFound, "user_not_found"},
		{"unexpected", errors.New("pq: connection refused to 10.0.0.5"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := New(&stubService{err: tc.err})
			rec := request(h, http.MethodGet, "/users/1", "")

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			e := decodeErr(t, rec)
			if e.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if tc.wantStatus == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "10.0.0.5") {
				t.Errorf("internal error details leaked to client: %s", rec.Body.String())
			}
		})
	}
}

func TestValidationDetailsAreReturnedPerField(t *testing.T) {
	svc := &stubService{err: &domain.ValidationError{Fields: []domain.FieldError{
		{Field: "name", Message: "too short"},
		{Field: "age", Message: "out of range"},
	}}}
	rec := request(New(svc), http.MethodPost, "/users", `{"name":"x","email":"a@b.cc"}`)

	e := decodeErr(t, rec)
	if len(e.Error.Details) != 2 || e.Error.Details[0].Field != "name" || e.Error.Details[1].Field != "age" {
		t.Fatalf("details = %+v", e.Error.Details)
	}
}

func TestCreate_PassesDecodedDataToService(t *testing.T) {
	svc := &stubService{user: domain.User{ID: 5, Name: "Анна", Email: "a@b.cc"}}
	rec := request(New(svc), http.MethodPost, "/users", `{"name":"Анна","email":"a@b.cc","age":30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc != "/users/5" {
		t.Errorf("Location = %q", loc)
	}
	if svc.gotData.Name != "Анна" || svc.gotData.Email != "a@b.cc" || svc.gotData.Age == nil || *svc.gotData.Age != 30 {
		t.Errorf("service got %+v", svc.gotData)
	}
}

func TestUpdate_PassesIDAndData(t *testing.T) {
	svc := &stubService{user: domain.User{ID: 9}}
	rec := request(New(svc), http.MethodPut, "/users/9", `{"name":"Анна","email":"a@b.cc"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if svc.gotID != 9 || svc.gotData.Name != "Анна" {
		t.Errorf("service got id=%d data=%+v", svc.gotID, svc.gotData)
	}
}

func TestDelete_Returns204WithoutBody(t *testing.T) {
	rec := request(New(&stubService{}), http.MethodDelete, "/users/3", "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body)
	}
}

func TestList_ReturnsJSONArray(t *testing.T) {
	svc := &stubService{users: []domain.User{{ID: 1, Name: "А1"}, {ID: 2, Name: "Б2"}}}
	rec := request(New(svc), http.MethodGet, "/users", "")

	var got []domain.User
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 2 {
		t.Fatalf("body = %s (%v)", rec.Body, err)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestBadInput_NeverReachesService(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		wantCode                 string
	}{
		{"id not a number", "GET", "/users/abc", "", 400, "invalid_id"},
		{"id zero", "GET", "/users/0", "", 400, "invalid_id"},
		{"id negative", "DELETE", "/users/-1", "", 400, "invalid_id"},
		{"id overflow", "GET", "/users/99999999999999999999", "", 400, "invalid_id"},
		{"empty body", "POST", "/users", "", 400, "empty_body"},
		{"broken json", "POST", "/users", `{"name":`, 400, "invalid_json"},
		{"not json", "POST", "/users", `hello`, 400, "invalid_json"},
		{"two objects", "POST", "/users", `{"name":"Анна"}{"name":"Б"}`, 400, "invalid_json"},
		{"unknown field", "POST", "/users", `{"name":"Анна","nmae":"x"}`, 400, "unknown_field"},
		{"wrong type", "POST", "/users", `{"name":"Анна","email":"a@b.cc","age":"ten"}`, 400, "validation_failed"},
		{"name is number", "PUT", "/users/1", `{"name":5}`, 400, "validation_failed"},
		{"unknown route", "GET", "/nope", "", 404, "not_found"},
		{"wrong method", "PATCH", "/users/1", "", 405, "method_not_allowed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubService{}
			rec := request(New(svc), tc.method, tc.path, tc.body)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body)
			}
			if e := decodeErr(t, rec); e.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if svc.calls != 0 {
				t.Errorf("service was called %d times, want 0", svc.calls)
			}
		})
	}
}

func TestBodyTooLarge(t *testing.T) {
	body := `{"name":"` + strings.Repeat("a", maxBodyBytes+10) + `"}`
	rec := request(New(&stubService{}), http.MethodPost, "/users", body)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
	if e := decodeErr(t, rec); e.Error.Code != "payload_too_large" {
		t.Errorf("code = %q", e.Error.Code)
	}
}

func TestPanicIsRecoveredAs500(t *testing.T) {
	h := New(&stubService{panicWith: "secret internal detail"})
	rec := request(h, http.MethodGet, "/users", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if e := decodeErr(t, rec); e.Error.Code != "internal_error" {
		t.Errorf("code = %q", e.Error.Code)
	}
	if strings.Contains(rec.Body.String(), "secret internal detail") {
		t.Error("panic value leaked to client")
	}
}

func TestHealthEchoAndDocs(t *testing.T) {
	h := New(&stubService{})

	if rec := request(h, http.MethodGet, "/health", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Errorf("health: %d %s", rec.Code, rec.Body)
	}

	rec := request(h, http.MethodPost, "/echo?x=1", "привет")
	var echo map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &echo); err != nil {
		t.Fatal(err)
	}
	if echo["method"] != "POST" || echo["body"] != "привет" {
		t.Errorf("echo = %v", echo)
	}

	if rec := request(h, http.MethodGet, "/openapi.yaml", ""); rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("openapi:")) {
		t.Errorf("openapi: %d", rec.Code)
	}
	if rec := request(h, http.MethodGet, "/docs", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "swagger") {
		t.Errorf("docs: %d", rec.Code)
	}
}
