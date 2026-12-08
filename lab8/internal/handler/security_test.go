package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"webapp/internal/domain"
)

// ---- защитные заголовки ----------------------------------------------------------

func TestSecurityHeaders_OnEveryKindOfResponse(t *testing.T) {
	h := New(newStub(), &stubPosts{})

	cases := []struct {
		name, method, path string
		want               int
	}{
		{"ok", "GET", "/health", 200},
		{"unauthorized", "GET", "/me", 401},
		{"not found", "GET", "/nope", 404},
		{"method not allowed", "PATCH", "/me", 405},
		{"bad request", "POST", "/auth/login", 400},
		{"openapi", "GET", "/openapi.yaml", 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(h, tc.method, tc.path, "")
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			for header, want := range map[string]string{
				"X-Content-Type-Options":  "nosniff",
				"X-Frame-Options":         "DENY",
				"Referrer-Policy":         "no-referrer",
				"Cache-Control":           "no-store",
				"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
			} {
				if got := rec.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

func TestSecurityHeaders_DocsPageKeepsWorkingButStaysProtected(t *testing.T) {
	rec := request(New(newStub(), nil), "GET", "/docs", "")
	if rec.Header().Get("Content-Security-Policy") != "" {
		t.Error("a strict CSP would block Swagger UI, which loads from a CDN")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("the docs page must keep the other protective headers")
	}
}

// ---- CORS ------------------------------------------------------------------------

func corsHandler(origins ...string) http.Handler {
	return New(newStub(), nil, WithCORS(origins))
}

func TestCORS_Preflight(t *testing.T) {
	h := corsHandler("https://app.example.com", "http://localhost:3000")

	t.Run("allowed origin", func(t *testing.T) {
		rec := request(h, "OPTIONS", "/posts", "",
			"Origin", "https://app.example.com",
			"Access-Control-Request-Method", "PUT",
			"Access-Control-Request-Headers", "authorization")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d", rec.Code)
		}
		hd := rec.Header()
		if hd.Get("Access-Control-Allow-Origin") != "https://app.example.com" {
			t.Errorf("Allow-Origin = %q", hd.Get("Access-Control-Allow-Origin"))
		}
		for _, m := range []string{"GET", "POST", "PUT", "DELETE"} {
			if !strings.Contains(hd.Get("Access-Control-Allow-Methods"), m) {
				t.Errorf("method %s not allowed: %q", m, hd.Get("Access-Control-Allow-Methods"))
			}
		}
		if !strings.Contains(hd.Get("Access-Control-Allow-Headers"), "Authorization") {
			t.Errorf("Allow-Headers = %q", hd.Get("Access-Control-Allow-Headers"))
		}
		if hd.Get("Access-Control-Max-Age") != "600" {
			t.Errorf("Max-Age = %q", hd.Get("Access-Control-Max-Age"))
		}
		if hd.Get("Access-Control-Allow-Credentials") != "" {
			t.Error("credentials are not used (Bearer header, not cookies) and must not be allowed")
		}
		if rec.Body.Len() != 0 {
			t.Errorf("preflight must have no body, got %q", rec.Body)
		}
	})

	t.Run("second allowed origin", func(t *testing.T) {
		rec := request(h, "OPTIONS", "/me", "", "Origin", "http://localhost:3000", "Access-Control-Request-Method", "GET")
		if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
			t.Errorf("status %d, origin %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("foreign origin is refused", func(t *testing.T) {
		for _, origin := range []string{
			"https://evil.example.org",
			"https://app.example.com.evil.org", // «похожий» адрес: сравнение должно быть точным
			"http://app.example.com",           // другая схема
			"https://app.example.com:8443",     // другой порт
			"https://APP.example.com",          // браузер шлёт хост в нижнем регистре; иное — не наш источник
			"null",                             // источник песочницы/file://
		} {
			rec := request(h, "OPTIONS", "/posts", "", "Origin", origin, "Access-Control-Request-Method", "GET")
			if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != "cors_origin_not_allowed" {
				t.Errorf("origin %q: status %d, body %s", origin, rec.Code, rec.Body)
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("origin %q got an Allow-Origin header", origin)
			}
		}
	})
}

func TestCORS_ActualRequests(t *testing.T) {
	h := corsHandler("https://app.example.com")

	t.Run("allowed origin gets the headers and the normal response", func(t *testing.T) {
		rec := request(h, "GET", "/health", "", "Origin", "https://app.example.com")
		if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
			t.Fatalf("status %d, origin %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
		if rec.Header().Get("Access-Control-Expose-Headers") != "Location" {
			t.Errorf("Expose-Headers = %q", rec.Header().Get("Access-Control-Expose-Headers"))
		}
	})

	t.Run("foreign origin gets no permission headers", func(t *testing.T) {
		rec := request(h, "GET", "/health", "", "Origin", "https://evil.example.org")
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Error("foreign origin must not be allowed to read the response")
		}
	})

	t.Run("no Origin header means no CORS headers (curl, server-to-server)", func(t *testing.T) {
		rec := request(h, "GET", "/health", "")
		if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("status %d, origin %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("responses vary by Origin so caches do not mix them up", func(t *testing.T) {
		for _, origin := range []string{"", "https://app.example.com", "https://evil.example.org"} {
			var rec *httptest.ResponseRecorder
			if origin == "" {
				rec = request(h, "GET", "/health", "")
			} else {
				rec = request(h, "GET", "/health", "", "Origin", origin)
			}
			if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
				t.Errorf("origin %q: Vary = %q", origin, rec.Header().Get("Vary"))
			}
		}
	})

	t.Run("CORS does not bypass authentication", func(t *testing.T) {
		rec := request(h, "GET", "/me", "", "Origin", "https://app.example.com")
		assertUnauthorized(t, rec, "missing_token", "GET /me with allowed origin")
	})

	t.Run("errors from allowed origins carry the headers too", func(t *testing.T) {
		rec := request(h, "GET", "/nope", "", "Origin", "https://app.example.com")
		if rec.Code != 404 || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
			t.Errorf("status %d, origin %q: the page must be able to read error bodies", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})
}

func TestCORS_DisabledByDefault(t *testing.T) {
	h := New(newStub(), nil) // без WithCORS
	rec := request(h, "OPTIONS", "/posts", "", "Origin", "https://app.example.com", "Access-Control-Request-Method", "GET")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS must be off unless origins are configured")
	}
	rec = request(h, "GET", "/health", "", "Origin", "https://app.example.com")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS must be off unless origins are configured")
	}
}

// ---- матрица прав доступа --------------------------------------------------------

// publicRoutes — ЕДИНСТВЕННЫЕ маршруты, доступные без токена. Любой другой маршрут обязан
// требовать вход. Добавляя маршрут, вы либо делаете его защищённым (ничего менять не нужно),
// либо осознанно вносите сюда, и это видно в ревью.
var publicRoutes = map[string]bool{
	"GET /health":         true,
	"/echo":               true,
	"GET /openapi.yaml":   true,
	"GET /docs":           true,
	"POST /auth/register": true,
	"POST /auth/login":    true,
}

func splitPattern(p string) (method, path string) {
	method, path = "GET", p
	if m, rest, ok := strings.Cut(p, " "); ok {
		method, path = m, rest
	}
	return method, strings.ReplaceAll(path, "{id}", "1")
}

func TestEveryNonPublicRouteRequiresAuthentication(t *testing.T) {
	_, patterns := buildRoutes(newStub(), &stubPosts{})

	if len(patterns) < 15 {
		t.Fatalf("only %d routes discovered: the test would prove nothing", len(patterns))
	}
	for p := range publicRoutes { // защита от опечаток: публичный маршрут должен существовать
		found := false
		for _, got := range patterns {
			found = found || got == p
		}
		if !found {
			t.Errorf("publicRoutes lists %q, but no such route is registered", p)
		}
	}

	protected := 0
	for _, pattern := range patterns {
		if publicRoutes[pattern] {
			continue
		}
		protected++
		method, path := splitPattern(pattern)

		// 1. совсем без токена
		svc, posts := newStub(), &stubPosts{}
		rec := request(New(svc, posts), method, path, `{"title":"t","body":"b","version":1}`)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d without a token, want 401", pattern, rec.Code)
		}
		if svc.calls != 0 || posts.calls != 0 {
			t.Errorf("%s: business logic ran without authentication", pattern)
		}

		// 2. с токеном, который сервис не признаёт
		svc, posts = newStub(), &stubPosts{}
		svc.authErr = domain.ErrInvalidToken
		rec = request(New(svc, posts), method, path, `{"title":"t","body":"b","version":1}`, "Authorization", bearer)
		if rec.Code != http.StatusUnauthorized || svc.calls != 0 || posts.calls != 0 {
			t.Errorf("%s: invalid token → status %d, calls %d/%d", pattern, rec.Code, svc.calls, posts.calls)
		}
	}
	if protected < 12 {
		t.Errorf("only %d protected routes checked", protected)
	}
}
