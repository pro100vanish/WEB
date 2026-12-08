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
	"time"

	"webapp/internal/domain"
)

// stubService — mock бизнес-логики. Возвращает заранее заданный результат и
// запоминает, с какими аргументами его вызвали.
type stubService struct {
	user    domain.User
	users   []domain.User
	session domain.Session
	err     error // ошибка бизнес-методов (не Authenticate)

	authID    int64 // кого «опознаёт» токен
	authErr   error
	panicWith any

	gotToken    string
	gotID       int64
	gotData     domain.UserData
	gotRegister domain.RegisterData
	gotEmail    string
	gotPassword string
	authCalls   int
	calls       int // вызовы бизнес-методов (без Authenticate)
}

func newStub() *stubService { return &stubService{authID: 1} }

func (s *stubService) hit() {
	s.calls++
	if s.panicWith != nil {
		panic(s.panicWith)
	}
}

func (s *stubService) Authenticate(_ context.Context, token string) (int64, error) {
	s.authCalls++
	s.gotToken = token
	return s.authID, s.authErr
}

func (s *stubService) Register(_ context.Context, r domain.RegisterData) (domain.User, error) {
	s.hit()
	s.gotRegister = r
	return s.user, s.err
}

func (s *stubService) Login(_ context.Context, email, password string) (domain.Session, error) {
	s.hit()
	s.gotEmail, s.gotPassword = email, password
	return s.session, s.err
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

const bearer = "Bearer good-token"

// request выполняет запрос напрямую через handler, без сети.
func request(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func authed(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	return request(h, method, path, body, "Authorization", bearer)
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

// ---- отображение ошибок ----------------------------------------------------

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
			svc := newStub()
			svc.err = tc.err
			rec := authed(New(svc, nil), http.MethodGet, "/users/1", "")

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if e := decodeErr(t, rec); e.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if tc.wantStatus == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "10.0.0.5") {
				t.Errorf("internal error details leaked to client: %s", rec.Body.String())
			}
		})
	}
}

func TestValidationDetailsAreReturnedPerField(t *testing.T) {
	svc := newStub()
	svc.err = &domain.ValidationError{Fields: []domain.FieldError{
		{Field: "name", Message: "too short"},
		{Field: "password", Message: "too short"},
	}}
	rec := request(New(svc, nil), http.MethodPost, "/auth/register", `{"name":"x","email":"a@b.cc","password":"1"}`)

	e := decodeErr(t, rec)
	if len(e.Error.Details) != 2 || e.Error.Details[0].Field != "name" || e.Error.Details[1].Field != "password" {
		t.Fatalf("details = %+v", e.Error.Details)
	}
}

// ---- аутентификация --------------------------------------------------------

func TestProtectedRoutes_RequireAValidToken(t *testing.T) {
	routes := []struct{ method, path, body string }{
		{"GET", "/me", ""},
		{"PUT", "/me", `{"name":"Анна","email":"a@b.cc"}`},
		{"DELETE", "/me", ""},
		{"GET", "/users", ""},
		{"GET", "/users/1", ""},
	}

	t.Run("no header", func(t *testing.T) {
		for _, rt := range routes {
			svc := newStub()
			rec := request(New(svc, nil), rt.method, rt.path, rt.body)
			assertUnauthorized(t, rec, "missing_token", rt.method+" "+rt.path)
			if svc.calls != 0 || svc.authCalls != 0 {
				t.Errorf("%s %s: service touched without a token", rt.method, rt.path)
			}
		}
	})

	t.Run("wrong scheme or empty token", func(t *testing.T) {
		for _, h := range []string{"Basic dXNlcjpwYXNz", "Bearer", "Bearer ", "good-token", "Token good-token"} {
			svc := newStub()
			rec := request(New(svc, nil), "GET", "/me", "", "Authorization", h)
			assertUnauthorized(t, rec, "missing_token", h)
			if svc.authCalls != 0 {
				t.Errorf("%q: Authenticate must not be called", h)
			}
		}
	})

	t.Run("invalid token", func(t *testing.T) {
		for _, rt := range routes {
			svc := newStub()
			svc.authErr = domain.ErrInvalidToken
			rec := authed(New(svc, nil), rt.method, rt.path, rt.body)
			assertUnauthorized(t, rec, "invalid_token", rt.method+" "+rt.path)
			if svc.calls != 0 {
				t.Errorf("%s %s: business logic ran with an invalid token", rt.method, rt.path)
			}
		}
	})

	t.Run("expired token", func(t *testing.T) {
		svc := newStub()
		svc.authErr = domain.ErrTokenExpired
		assertUnauthorized(t, authed(New(svc, nil), "GET", "/me", ""), "token_expired", "expired")
	})

	t.Run("infrastructure failure is a 500, not a 401", func(t *testing.T) {
		svc := newStub()
		svc.authErr = errors.New("db down")
		if rec := authed(New(svc, nil), "GET", "/me", ""); rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("scheme is case-insensitive and token is passed verbatim", func(t *testing.T) {
		svc := newStub()
		rec := request(New(svc, nil), "GET", "/me", "", "Authorization", "bEaReR  abc.def.ghi ")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if svc.gotToken != "abc.def.ghi" {
			t.Errorf("token = %q", svc.gotToken)
		}
	})
}

func assertUnauthorized(t *testing.T, rec *httptest.ResponseRecorder, wantCode, what string) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("%s: status = %d, want 401", what, rec.Code)
		return
	}
	if e := decodeErr(t, rec); e.Error.Code != wantCode {
		t.Errorf("%s: code = %q, want %q", what, e.Error.Code, wantCode)
	}
	if rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("%s: missing WWW-Authenticate header", what)
	}
}

func TestPublicRoutesNeedNoToken(t *testing.T) {
	for _, p := range []string{"/health", "/openapi.yaml", "/docs"} {
		svc := newStub()
		if rec := request(New(svc, nil), "GET", p, ""); rec.Code != http.StatusOK || svc.authCalls != 0 {
			t.Errorf("%s: status %d, authCalls %d", p, rec.Code, svc.authCalls)
		}
	}
}

// ---- регистрация и вход ----------------------------------------------------

func TestRegister_PassesDataAndNeverEchoesThePassword(t *testing.T) {
	svc := newStub()
	svc.user = domain.User{ID: 5, Name: "Анна", Email: "a@b.cc"}
	rec := request(New(svc, nil), "POST", "/auth/register", `{"name":"Анна","email":"a@b.cc","password":"s3cret-pass","age":30}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Location") != "/users/5" {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	r := svc.gotRegister
	if r.Name != "Анна" || r.Email != "a@b.cc" || r.Password != "s3cret-pass" || r.Age == nil || *r.Age != 30 {
		t.Errorf("service got %+v", r)
	}
	if body := strings.ToLower(rec.Body.String()); strings.Contains(body, "s3cret") || strings.Contains(body, "password") || strings.Contains(body, "hash") {
		t.Errorf("response exposes credentials: %s", rec.Body)
	}
}

func TestLogin(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := newStub()
		svc.session = domain.Session{Token: "jwt-here", ExpiresAt: time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)}
		rec := request(New(svc, nil), "POST", "/auth/login", `{"email":"A@B.cc","password":"pw"}`)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		var got map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if got["token"] != "jwt-here" || got["expiresAt"] != "2026-12-07T13:00:00Z" {
			t.Errorf("body = %v", got)
		}
		if svc.gotEmail != "A@B.cc" || svc.gotPassword != "pw" {
			t.Errorf("service got %q / %q", svc.gotEmail, svc.gotPassword)
		}
	})

	t.Run("bad credentials", func(t *testing.T) {
		svc := newStub()
		svc.err = domain.ErrInvalidCredentials
		assertUnauthorized(t, request(New(svc, nil), "POST", "/auth/login", `{"email":"a@b.cc","password":"x"}`), "invalid_credentials", "login")
	})

	t.Run("malformed bodies never reach the service", func(t *testing.T) {
		for _, body := range []string{``, `{`, `{"email":"a@b.cc","pass":"x"}`, `{"email":5}`} {
			svc := newStub()
			if rec := request(New(svc, nil), "POST", "/auth/login", body); rec.Code != http.StatusBadRequest || svc.calls != 0 {
				t.Errorf("%q: status %d, calls %d", body, rec.Code, svc.calls)
			}
		}
	})
}

// ---- профиль и пользователи ------------------------------------------------

func TestMe_UsesTheIdentityFromTheToken(t *testing.T) {
	svc := newStub()
	svc.authID = 9
	svc.user = domain.User{ID: 9, Name: "Анна"}
	h := New(svc, nil)

	if rec := authed(h, "GET", "/me", ""); rec.Code != 200 || svc.gotID != 9 {
		t.Fatalf("GET /me: status %d, id %d", rec.Code, svc.gotID)
	}

	// Клиент не может подсунуть чужой id в теле: поле неизвестно и запрос отклоняется.
	if rec := authed(h, "PUT", "/me", `{"id":2,"name":"Анна","email":"a@b.cc"}`); rec.Code != 400 {
		t.Errorf("PUT /me with id in body: status %d, want 400", rec.Code)
	}

	svc.gotID = 0
	if rec := authed(h, "PUT", "/me", `{"name":"Анна","email":"a@b.cc","age":20}`); rec.Code != 200 {
		t.Fatalf("PUT /me: %d %s", rec.Code, rec.Body)
	}
	if svc.gotID != 9 || svc.gotData.Name != "Анна" || svc.gotData.Age == nil || *svc.gotData.Age != 20 {
		t.Errorf("service got id=%d data=%+v", svc.gotID, svc.gotData)
	}

	svc.gotID = 0
	if rec := authed(h, "DELETE", "/me", ""); rec.Code != 204 || rec.Body.Len() != 0 || svc.gotID != 9 {
		t.Errorf("DELETE /me: status %d body %q id %d", rec.Code, rec.Body, svc.gotID)
	}
}

func TestUsersList_And_Get(t *testing.T) {
	svc := newStub()
	svc.users = []domain.User{{ID: 1, Name: "А1"}, {ID: 2, Name: "Б2"}}
	svc.user = domain.User{ID: 2, Name: "Б2"}
	h := New(svc, nil)

	rec := authed(h, "GET", "/users", "")
	var got []domain.User
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 2 {
		t.Fatalf("list: %s (%v)", rec.Body, err)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}

	if rec := authed(h, "GET", "/users/2", ""); rec.Code != 200 || svc.gotID != 2 {
		t.Errorf("get: status %d, id %d", rec.Code, svc.gotID)
	}
}

func TestOldWriteRoutesAreGone(t *testing.T) {
	// Изменять и удалять чужие учётные записи через /users/{id} нельзя вообще.
	for _, rt := range []struct{ m, p string }{{"POST", "/users"}, {"PUT", "/users/1"}, {"DELETE", "/users/1"}} {
		rec := authed(New(newStub(), nil), rt.m, rt.p, `{}`)
		if rec.Code != 405 && rec.Code != 404 {
			t.Errorf("%s %s: status %d, want 404/405", rt.m, rt.p, rec.Code)
		}
	}
}

// ---- плохой ввод -----------------------------------------------------------

func TestBadInput_NeverReachesService(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		withToken                bool
		wantStatus               int
		wantCode                 string
	}{
		{"id not a number", "GET", "/users/abc", "", true, 400, "invalid_id"},
		{"id zero", "GET", "/users/0", "", true, 400, "invalid_id"},
		{"id negative", "GET", "/users/-1", "", true, 400, "invalid_id"},
		{"id overflow", "GET", "/users/99999999999999999999", "", true, 400, "invalid_id"},
		{"empty body", "POST", "/auth/register", "", false, 400, "empty_body"},
		{"broken json", "POST", "/auth/register", `{"name":`, false, 400, "invalid_json"},
		{"not json", "POST", "/auth/register", `hello`, false, 400, "invalid_json"},
		{"two objects", "POST", "/auth/register", `{"name":"Анна"}{"name":"Б"}`, false, 400, "invalid_json"},
		{"unknown field", "POST", "/auth/register", `{"name":"Анна","nmae":"x"}`, false, 400, "unknown_field"},
		{"wrong type", "POST", "/auth/register", `{"name":"Анна","email":"a@b.cc","password":"12345678","age":"ten"}`, false, 400, "validation_failed"},
		{"name is number", "PUT", "/me", `{"name":5}`, true, 400, "validation_failed"},
		{"unknown route", "GET", "/nope", "", false, 404, "not_found"},
		{"wrong method", "PATCH", "/me", "", false, 405, "method_not_allowed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newStub()
			var rec *httptest.ResponseRecorder
			if tc.withToken {
				rec = authed(New(svc, nil), tc.method, tc.path, tc.body)
			} else {
				rec = request(New(svc, nil), tc.method, tc.path, tc.body)
			}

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
	rec := request(New(newStub(), nil), "POST", "/auth/register", body)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
	if e := decodeErr(t, rec); e.Error.Code != "payload_too_large" {
		t.Errorf("code = %q", e.Error.Code)
	}
}

func TestPanicIsRecoveredAs500(t *testing.T) {
	svc := newStub()
	svc.panicWith = "secret internal detail"
	rec := authed(New(svc, nil), "GET", "/users", "")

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
	h := New(newStub(), nil)

	if rec := request(h, "GET", "/health", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Errorf("health: %d %s", rec.Code, rec.Body)
	}

	rec := request(h, "POST", "/echo?x=1", "привет")
	var echo map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &echo); err != nil {
		t.Fatal(err)
	}
	if echo["method"] != "POST" || echo["body"] != "привет" {
		t.Errorf("echo = %v", echo)
	}

	if rec := request(h, "GET", "/openapi.yaml", ""); rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("openapi:")) {
		t.Errorf("openapi: %d", rec.Code)
	}
	if rec := request(h, "GET", "/docs", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "swagger") {
		t.Errorf("docs: %d", rec.Code)
	}
}

// decodeBody разбирает JSON-ответ в map.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("not a JSON object: %q (%v)", rec.Body.String(), err)
	}
	return m
}
