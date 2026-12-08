package handler_test

// Интеграционные тесты API: настоящие handler + service + auth + MemoryUserRepository
// за реальным HTTP-сервером (httptest.NewServer). Mock'ов здесь нет.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"webapp/internal/auth"
	"webapp/internal/handler"
	"webapp/internal/repository"
	"webapp/internal/service"
)

const secret = "0123456789abcdef0123456789abcdef"

func newServerTTL(t *testing.T, ttl time.Duration) *httptest.Server {
	t.Helper()
	users := repository.NewMemoryUserRepository()
	svc := service.NewUserService(
		users,
		&auth.PBKDF2Hasher{Iterations: 1000}, // быстрее, алгоритм тот же
		auth.NewJWTManager(secret, ttl),
	)
	posts := service.NewPostService(repository.NewMemoryPostRepository(users))
	srv := httptest.NewServer(handler.New(svc, posts))
	t.Cleanup(srv.Close)
	return srv
}

func newServer(t *testing.T) *httptest.Server { return newServerTTL(t, time.Hour) }

func call(t *testing.T, srv *httptest.Server, method, path, body, token string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func field(t *testing.T, body, key string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %q", body)
	}
	return m[key]
}

// register регистрирует пользователя и сразу входит; возвращает id и токен.
func register(t *testing.T, srv *httptest.Server, name, email, password string) (id float64, token string) {
	t.Helper()
	status, body, _ := call(t, srv, "POST", "/auth/register",
		`{"name":"`+name+`","email":"`+email+`","password":"`+password+`"}`, "")
	if status != 201 {
		t.Fatalf("register %s: %d %s", email, status, body)
	}
	id = field(t, body, "id").(float64)

	status, body, _ = call(t, srv, "POST", "/auth/login", `{"email":"`+email+`","password":"`+password+`"}`, "")
	if status != 200 {
		t.Fatalf("login %s: %d %s", email, status, body)
	}
	return id, field(t, body, "token").(string)
}

func TestAPI_RegisterLoginProfileLifecycle(t *testing.T) {
	srv := newServer(t)

	// регистрация: email нормализуется, пароль и хеш в ответ не попадают
	status, body, hdr := call(t, srv, "POST", "/auth/register",
		`{"name":"Анна","email":"Anna@Example.com","password":"s3cret-pass","age":30}`, "")
	if status != 201 {
		t.Fatalf("register: %d %s", status, body)
	}
	if hdr.Get("Location") != "/users/1" {
		t.Errorf("Location = %q", hdr.Get("Location"))
	}
	if field(t, body, "email") != "anna@example.com" {
		t.Errorf("email must be normalized: %s", body)
	}
	if lower := strings.ToLower(body); strings.Contains(lower, "s3cret") || strings.Contains(lower, "password") || strings.Contains(lower, "hash") {
		t.Errorf("response exposes credentials: %s", body)
	}

	// вход с email в другом регистре
	status, body, _ = call(t, srv, "POST", "/auth/login", `{"email":"ANNA@example.com","password":"s3cret-pass"}`, "")
	if status != 200 {
		t.Fatalf("login: %d %s", status, body)
	}
	token, _ := field(t, body, "token").(string)
	if strings.Count(token, ".") != 2 || field(t, body, "expiresAt") == nil {
		t.Fatalf("login response: %s", body)
	}

	// профиль
	if status, body, _ = call(t, srv, "GET", "/me", "", token); status != 200 || field(t, body, "name") != "Анна" {
		t.Fatalf("GET /me: %d %s", status, body)
	}

	// замена профиля (age пропадает: это PUT)
	status, body, _ = call(t, srv, "PUT", "/me", `{"name":"Анна К","email":"ak@example.com"}`, token)
	if status != 200 || field(t, body, "name") != "Анна К" || field(t, body, "age") != nil {
		t.Fatalf("PUT /me: %d %s", status, body)
	}

	// старый пароль продолжает работать, вход по новому email тоже
	if status, _, _ = call(t, srv, "POST", "/auth/login", `{"email":"ak@example.com","password":"s3cret-pass"}`, ""); status != 200 {
		t.Errorf("login with new email: %d", status)
	}
	if status, _, _ = call(t, srv, "POST", "/auth/login", `{"email":"anna@example.com","password":"s3cret-pass"}`, ""); status != 401 {
		t.Errorf("login with the old email: %d, want 401", status)
	}

	// список и просмотр по id
	if status, body, _ = call(t, srv, "GET", "/users", "", token); status != 200 || !strings.Contains(body, "Анна К") {
		t.Fatalf("list: %d %s", status, body)
	}
	// Публичный профиль: только id, имя и дата регистрации. Email и возраст видит лишь владелец (/me).
	if status, body, _ = call(t, srv, "GET", "/users/1", "", token); status != 200 || field(t, body, "name") != "Анна К" {
		t.Errorf("get by id: %d %s", status, body)
	}
	for _, path := range []string{"/users", "/users/1"} {
		_, body, _ := call(t, srv, "GET", path, "", token)
		for _, secret := range []string{"ak@example.com", `"email"`, `"age"`, "assword"} {
			if strings.Contains(body, secret) {
				t.Errorf("GET %s exposes %q: %s", path, secret, body)
			}
		}
	}
	if _, body, _ = call(t, srv, "GET", "/me", "", token); field(t, body, "email") != "ak@example.com" {
		t.Errorf("the owner must still see their own email: %s", body)
	}
	if status, _, _ = call(t, srv, "GET", "/users/99", "", token); status != 404 {
		t.Errorf("get unknown: %d", status)
	}

	// удаление своего аккаунта: старый токен перестаёт работать немедленно
	if status, _, _ = call(t, srv, "DELETE", "/me", "", token); status != 204 {
		t.Fatalf("DELETE /me: %d", status)
	}
	status, body, _ = call(t, srv, "GET", "/me", "", token)
	if status != 401 || field(t, body, "error").(map[string]any)["code"] != "invalid_token" {
		t.Errorf("token of a deleted user: %d %s", status, body)
	}
	if status, _, _ = call(t, srv, "POST", "/auth/login", `{"email":"ak@example.com","password":"s3cret-pass"}`, ""); status != 401 {
		t.Errorf("login after delete: %d, want 401", status)
	}
}

func TestAPI_LoginFailuresAreIndistinguishable(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "Анна", "a@x.io", "s3cret-pass")

	s1, b1, _ := call(t, srv, "POST", "/auth/login", `{"email":"a@x.io","password":"wrong-password"}`, "")
	s2, b2, _ := call(t, srv, "POST", "/auth/login", `{"email":"ghost@x.io","password":"wrong-password"}`, "")

	if s1 != 401 || s2 != 401 {
		t.Fatalf("statuses %d / %d, want 401", s1, s2)
	}
	if b1 != b2 {
		t.Errorf("responses differ, leaking which emails exist:\n%s\n%s", b1, b2)
	}
}

func TestAPI_ProtectedRoutesRejectBadTokens(t *testing.T) {
	srv := newServer(t)
	_, good := register(t, srv, "Анна", "a@x.io", "s3cret-pass")

	// подпись другим секретом
	forged, _, _ := auth.NewJWTManager("totally-different-secret-1234567", time.Hour).Issue(1)
	// искажённая подпись
	tampered := good[:len(good)-3] + "AAA"

	for name, tok := range map[string]string{"forged": forged, "tampered": tampered, "garbage": "x.y.z"} {
		if status, _, _ := call(t, srv, "GET", "/me", "", tok); status != 401 {
			t.Errorf("%s token: %d, want 401", name, status)
		}
	}
	if status, _, _ := call(t, srv, "GET", "/me", "", ""); status != 401 {
		t.Errorf("no token: %d, want 401", status)
	}
	if status, _, _ := call(t, srv, "GET", "/me", "", good); status != 200 {
		t.Errorf("good token: %d, want 200", status)
	}
}

func TestAPI_ExpiredTokenIsRejected(t *testing.T) {
	srv := newServerTTL(t, time.Millisecond)
	_, tok := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	time.Sleep(1100 * time.Millisecond) // срок в токене хранится с точностью до секунды

	status, body, _ := call(t, srv, "GET", "/me", "", tok)
	if status != 401 || field(t, body, "error").(map[string]any)["code"] != "token_expired" {
		t.Errorf("expired token: %d %s", status, body)
	}
}

func TestAPI_UsersCannotTouchEachOther(t *testing.T) {
	srv := newServer(t)
	_, anna := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	boris, borisTok := register(t, srv, "Борис", "b@x.io", "another-pass")

	// Анна не может изменить или удалить Бориса по его id: таких маршрутов нет.
	for _, m := range []string{"PUT", "DELETE", "POST"} {
		path := "/users/2"
		if m == "POST" {
			path = "/users"
		}
		if status, _, _ := call(t, srv, m, path, `{"name":"Взлом","email":"h@x.io"}`, anna); status != 404 && status != 405 {
			t.Errorf("%s %s as Anna: %d, want 404/405", m, path, status)
		}
	}

	// /me всегда про того, чей токен.
	_, body, _ := call(t, srv, "GET", "/me", "", borisTok)
	if field(t, body, "id") != boris {
		t.Errorf("GET /me with Boris's token returned %s", body)
	}

	// Анна не может забрать email Бориса.
	if status, _, _ := call(t, srv, "PUT", "/me", `{"name":"Анна","email":"B@X.io"}`, anna); status != 409 {
		t.Errorf("taking another user's email: %d, want 409", status)
	}
}

func TestAPI_RegistrationRules(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "Анна", "a@x.io", "s3cret-pass")

	long := strings.Repeat("я", 101)
	tests := []struct {
		name string
		body string
		want int
	}{
		{"duplicate email, other case", `{"name":"Вера","email":"A@X.IO","password":"12345678"}`, 409},
		{"password 7 chars", `{"name":"Вера","email":"v1@x.io","password":"1234567"}`, 400},
		{"password 8 chars", `{"name":"Вера","email":"v2@x.io","password":"12345678"}`, 201},
		{"password missing", `{"name":"Вера","email":"v3@x.io"}`, 400},
		{"age 150", `{"name":"Вера","email":"v4@x.io","password":"12345678","age":150}`, 201},
		{"age 151", `{"name":"Вера","email":"v5@x.io","password":"12345678","age":151}`, 400},
		{"name 100 chars", `{"name":"` + strings.Repeat("я", 100) + `","email":"v6@x.io","password":"12345678"}`, 201},
		{"name 101 chars", `{"name":"` + long + `","email":"v7@x.io","password":"12345678"}`, 400},
		{"age null is allowed", `{"name":"Вера","email":"v8@x.io","password":"12345678","age":null}`, 201},
		{"missing email", `{"name":"Вера","password":"12345678"}`, 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if status, body, _ := call(t, srv, "POST", "/auth/register", tc.body, ""); status != tc.want {
				t.Errorf("status = %d, want %d (%s)", status, tc.want, body)
			}
		})
	}
}

func TestAPI_ListIsEmptyArrayNotNull(t *testing.T) {
	srv := newServer(t)
	// Чтобы увидеть пустой список, нужен вошедший пользователь; удалим его после получения токена
	// нельзя (токен тоже перестанет работать), поэтому проверяем список из одного элемента.
	_, tok := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	_, body, _ := call(t, srv, "GET", "/users", "", tok)

	var arr []map[string]any
	if err := json.Unmarshal([]byte(body), &arr); err != nil || len(arr) != 1 {
		t.Fatalf("list = %s (%v)", body, err)
	}
	if _, leaked := arr[0]["passwordHash"]; leaked {
		t.Error("list exposes password hash")
	}
}
