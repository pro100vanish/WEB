package handler

import (
	"net/http"
	"strings"
)

// Option настраивает handler.New.
type Option func(*options)

type options struct {
	corsOrigins []string
}

// WithCORS разрешает браузерным страницам с перечисленных источников (origin, например
// "https://app.example.com") обращаться к API из JavaScript. Без этой опции CORS-заголовки
// не отправляются, и API доступно из браузера только со своего же адреса.
func WithCORS(origins []string) Option {
	return func(o *options) { o.corsOrigins = origins }
}

// securityHeaders добавляет к каждому ответу защитные заголовки.
//
//   - nosniff: браузер не угадывает тип содержимого, JSON не станет «страницей»;
//   - X-Frame-Options и frame-ancestors: API нельзя встроить во фрейм (кликджекинг);
//   - Content-Security-Policy default-src 'none': ответ API ничего не может загружать и исполнять;
//   - no-referrer: адреса API не утекают на чужие сайты через заголовок Referer;
//   - no-store: ответы с персональными данными не оседают в кэшах браузера и прокси.
//
// Исключение: страница /docs загружает Swagger UI с CDN, поэтому строгий CSP ей не ставим.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.URL.Path != "/docs" {
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		}
		next.ServeHTTP(w, r)
	})
}

// cors реализует политику CORS по списку разрешённых источников.
//
// Что важно понимать:
//   - CORS защищает не сервер, а пользователя: запрос с чужой страницы всё равно доходит
//     до сервера, но браузер не отдаст ответ скрипту без разрешающего заголовка;
//   - источник сравнивается точно (схема + хост + порт), без масок;
//   - API использует заголовок Authorization, а не cookie, поэтому
//     Access-Control-Allow-Credentials не нужен и не отправляется;
//   - запросы без заголовка Origin (curl, другие серверы, same-origin GET) проходят как обычно.
func cors(allowed []string) func(http.Handler) http.Handler {
	set := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		set[o] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Ответ зависит от Origin: кэши не должны отдавать его другим источникам.
			w.Header().Add("Vary", "Origin")

			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}

			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if _, ok := set[origin]; !ok {
				if preflight {
					writeAPIError(w, errForbidden("cors_origin_not_allowed", "this origin is not allowed to call the API"))
					return
				}
				// Обычный запрос выполняется (это может быть и same-origin), но без
				// разрешающих заголовков браузер не покажет ответ чужой странице.
				next.ServeHTTP(w, r)
				return
			}

			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Expose-Headers", "Location")
			if preflight {
				h.Set("Access-Control-Allow-Methods", strings.Join([]string{"GET", "POST", "PUT", "DELETE"}, ", "))
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "600") // браузер запоминает ответ на 10 минут
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
