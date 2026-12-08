package handler_test

// Интеграционные тесты API: настоящие handler + service + MemoryUserRepository
// за реальным HTTP-сервером (httptest.NewServer). Mock'ов здесь нет.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"webapp/internal/handler"
	"webapp/internal/repository"
	"webapp/internal/service"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	repo := repository.NewMemoryUserRepository()
	srv := httptest.NewServer(handler.New(service.NewUserService(repo)))
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, srv *httptest.Server, method, path, body string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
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

func TestAPI_FullLifecycle(t *testing.T) {
	srv := newServer(t)

	// create
	status, body, hdr := call(t, srv, "POST", "/users", `{"name":"Анна","email":"Anna@Example.com","age":30}`)
	if status != 201 {
		t.Fatalf("create: %d %s", status, body)
	}
	if hdr.Get("Location") != "/users/1" {
		t.Errorf("Location = %q", hdr.Get("Location"))
	}
	if field(t, body, "email") != "anna@example.com" {
		t.Errorf("email must be normalized: %s", body)
	}

	// read
	if status, body, _ = call(t, srv, "GET", "/users/1", ""); status != 200 || field(t, body, "name") != "Анна" {
		t.Fatalf("get: %d %s", status, body)
	}

	// update
	status, body, _ = call(t, srv, "PUT", "/users/1", `{"name":"Анна К","email":"ak@example.com"}`)
	if status != 200 || field(t, body, "name") != "Анна К" {
		t.Fatalf("update: %d %s", status, body)
	}
	if field(t, body, "age") != nil {
		t.Errorf("PUT replaces the resource, age must be gone: %s", body)
	}

	// list
	if status, body, _ = call(t, srv, "GET", "/users", ""); status != 200 || !strings.Contains(body, "ak@example.com") {
		t.Fatalf("list: %d %s", status, body)
	}

	// delete, then it is gone
	if status, _, _ = call(t, srv, "DELETE", "/users/1", ""); status != 204 {
		t.Fatalf("delete: %d", status)
	}
	if status, _, _ = call(t, srv, "GET", "/users/1", ""); status != 404 {
		t.Fatalf("get after delete: %d", status)
	}
	if status, _, _ = call(t, srv, "DELETE", "/users/1", ""); status != 404 {
		t.Fatalf("second delete: %d", status)
	}
}

func TestAPI_EmailUniquenessRules(t *testing.T) {
	srv := newServer(t)
	call(t, srv, "POST", "/users", `{"name":"Анна","email":"a@x.io"}`)
	call(t, srv, "POST", "/users", `{"name":"Борис","email":"b@x.io"}`)

	if status, _, _ := call(t, srv, "POST", "/users", `{"name":"Вера","email":"A@X.IO"}`); status != 409 {
		t.Errorf("duplicate (different case): %d, want 409", status)
	}
	if status, _, _ := call(t, srv, "PUT", "/users/2", `{"name":"Борис","email":"a@x.io"}`); status != 409 {
		t.Errorf("update to someone else's email: %d, want 409", status)
	}
	if status, _, _ := call(t, srv, "PUT", "/users/2", `{"name":"Борис Н","email":"b@x.io"}`); status != 200 {
		t.Errorf("update keeping own email: %d, want 200", status)
	}
}

func TestAPI_ValidationBoundaries(t *testing.T) {
	srv := newServer(t)

	tests := []struct {
		name string
		body string
		want int
	}{
		{"age 1", `{"name":"Анна","email":"a1@x.io","age":1}`, 201},
		{"age 150", `{"name":"Анна","email":"a2@x.io","age":150}`, 201},
		{"age 0", `{"name":"Анна","email":"a3@x.io","age":0}`, 400},
		{"age 151", `{"name":"Анна","email":"a4@x.io","age":151}`, 400},
		{"name 2 chars", `{"name":"Аб","email":"a5@x.io"}`, 201},
		{"name 1 char", `{"name":"А","email":"a6@x.io"}`, 400},
		{"name 100 chars", `{"name":"` + strings.Repeat("я", 100) + `","email":"a7@x.io"}`, 201},
		{"name 101 chars", `{"name":"` + strings.Repeat("я", 101) + `","email":"a8@x.io"}`, 400},
		{"age null is allowed", `{"name":"Анна","email":"a9@x.io","age":null}`, 201},
		{"missing email", `{"name":"Анна"}`, 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if status, body, _ := call(t, srv, "POST", "/users", tc.body); status != tc.want {
				t.Errorf("status = %d, want %d (%s)", status, tc.want, body)
			}
		})
	}
}

func TestAPI_ListIsEmptyArrayNotNull(t *testing.T) {
	srv := newServer(t)
	_, body, _ := call(t, srv, "GET", "/users", "")
	if strings.TrimSpace(body) != "[]" {
		t.Errorf("empty list = %q, want []", body)
	}
}
