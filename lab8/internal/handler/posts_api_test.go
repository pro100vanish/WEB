package handler_test

// Сквозные тесты постов: настоящие handler + service + repository за HTTP-сервером.

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func postBody(title, body string) string {
	return fmt.Sprintf(`{"title":%q,"body":%q}`, title, body)
}

func editBody(title string, version int) string {
	return fmt.Sprintf(`{"title":%q,"body":"текст","version":%d}`, title, version)
}

func errCode(t *testing.T, body string) string {
	t.Helper()
	e, _ := field(t, body, "error").(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func createPost(t *testing.T, srv *httptest.Server, tok, title string) float64 {
	t.Helper()
	status, body, _ := call(t, srv, "POST", "/posts", postBody(title, "текст"), tok)
	if status != 201 {
		t.Fatalf("create post: %d %s", status, body)
	}
	return field(t, body, "id").(float64)
}

func postPath(id float64) string { return fmt.Sprintf("/posts/%d", int64(id)) }

func TestPostsAPI_Lifecycle(t *testing.T) {
	srv := newServer(t)
	_, anna := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	_, boris := register(t, srv, "Борис", "b@x.io", "another-pass")

	// создание
	status, body, hdr := call(t, srv, "POST", "/posts", postBody("  Привет  ", "Первый пост"), anna)
	if status != 201 || hdr.Get("Location") != "/posts/1" {
		t.Fatalf("create: %d %s %q", status, body, hdr.Get("Location"))
	}
	if field(t, body, "title") != "Привет" || field(t, body, "version") != float64(1) || field(t, body, "likesCount") != float64(0) {
		t.Errorf("created post: %s", body)
	}
	author, _ := field(t, body, "author").(map[string]any)
	if author["name"] != "Анна" || len(author) != 2 {
		t.Errorf("author must be exactly {id, name} (no email or hash): %v", author)
	}

	// лайки: идемпотентны и обратимы
	for i, want := range []float64{1, 1} {
		status, body, _ = call(t, srv, "PUT", "/posts/1/like", "", boris)
		if status != 200 || field(t, body, "likesCount") != want {
			t.Fatalf("like #%d: %d %s", i+1, status, body)
		}
	}
	if _, body, _ = call(t, srv, "DELETE", "/posts/1/like", "", boris); field(t, body, "likesCount") != float64(0) {
		t.Errorf("unlike: %s", body)
	}
	if _, body, _ = call(t, srv, "DELETE", "/posts/1/like", "", boris); field(t, body, "likesCount") != float64(0) {
		t.Errorf("second unlike must not go below zero: %s", body)
	}

	// чужой пост нельзя ни изменить, ни удалить (и о версиях он ничего не узнаёт)
	status, body, _ = call(t, srv, "PUT", "/posts/1", editBody("взлом", 999), boris)
	if status != 403 || errCode(t, body) != "forbidden" {
		t.Errorf("foreign edit: %d %s", status, body)
	}
	if status, _, _ = call(t, srv, "DELETE", "/posts/1", "", boris); status != 403 {
		t.Errorf("foreign delete: %d", status)
	}

	// редактирование: версия растёт, устаревшая версия даёт 409
	status, body, _ = call(t, srv, "PUT", "/posts/1", editBody("Новый", 1), anna)
	if status != 200 || field(t, body, "version") != float64(2) || field(t, body, "title") != "Новый" {
		t.Fatalf("edit: %d %s", status, body)
	}
	status, body, _ = call(t, srv, "PUT", "/posts/1", editBody("Опоздал", 1), anna)
	if status != 409 || errCode(t, body) != "version_conflict" {
		t.Errorf("stale edit: %d %s", status, body)
	}
	if status, body, _ = call(t, srv, "PUT", "/posts/1", `{"title":"t","body":"b"}`, anna); status != 400 {
		t.Errorf("edit without version: %d %s", status, body)
	}
	if _, body, _ = call(t, srv, "GET", "/posts/1", "", boris); field(t, body, "title") != "Новый" || field(t, body, "version") != float64(2) {
		t.Errorf("failed edits changed the post: %s", body)
	}

	// удаление
	if status, _, _ = call(t, srv, "DELETE", "/posts/1", "", anna); status != 204 {
		t.Fatalf("delete: %d", status)
	}
	for _, rt := range []struct{ m, p string }{{"GET", "/posts/1"}, {"PUT", "/posts/1/like"}, {"DELETE", "/posts/1"}} {
		status, body, _ = call(t, srv, rt.m, rt.p, "", boris)
		if status != 404 || errCode(t, body) != "post_not_found" {
			t.Errorf("%s %s after delete: %d %s", rt.m, rt.p, status, body)
		}
	}
	if status, body, _ = call(t, srv, "PUT", "/posts/1", editBody("x", 1), anna); status != 404 {
		t.Errorf("edit after delete: %d %s", status, body)
	}
}

func TestPostsAPI_ListPagingFilterAndAuthors(t *testing.T) {
	srv := newServer(t)
	annaID, anna := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	_, boris := register(t, srv, "Борис", "b@x.io", "another-pass")

	for i := 1; i <= 5; i++ {
		tok := anna
		if i%2 == 0 {
			tok = boris
		}
		createPost(t, srv, tok, fmt.Sprintf("п%d", i))
	}

	titles := func(query string) string {
		status, body, _ := call(t, srv, "GET", "/posts"+query, "", anna)
		if status != 200 {
			t.Fatalf("GET /posts%s: %d %s", query, status, body)
		}
		var ps []struct {
			Title  string `json:"title"`
			Author struct {
				Name string `json:"name"`
			} `json:"author"`
		}
		if err := json.Unmarshal([]byte(body), &ps); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range ps {
			if p.Author.Name == "" {
				t.Errorf("post %q came without an author", p.Title)
			}
			out = append(out, p.Title)
		}
		return strings.Join(out, ",")
	}

	if got := titles(""); got != "п5,п4,п3,п2,п1" {
		t.Errorf("default order: %s", got)
	}
	if got := titles("?limit=2"); got != "п5,п4" {
		t.Errorf("page 1: %s", got)
	}
	if got := titles("?limit=2&offset=2"); got != "п3,п2" {
		t.Errorf("page 2: %s", got)
	}
	if got := titles(fmt.Sprintf("?author_id=%d", int64(annaID))); got != "п5,п3,п1" {
		t.Errorf("by author: %s", got)
	}
	if got := titles("?author_id=999"); got != "" {
		t.Errorf("unknown author: %q", got)
	}
	if _, body, _ := call(t, srv, "GET", "/posts?author_id=999", "", anna); strings.TrimSpace(body) != "[]" {
		t.Errorf("empty result must be [], got %q", body)
	}

	for _, q := range []string{"?limit=0x", "?limit=101", "?limit=-1", "?offset=-1", "?offset=10001", "?author_id=abc"} {
		status, body, _ := call(t, srv, "GET", "/posts"+q, "", anna)
		if status != 400 || errCode(t, body) != "validation_failed" {
			t.Errorf("%s: %d %s", q, status, body)
		}
	}
	if status, _, _ := call(t, srv, "GET", "/posts?limit=100&offset=10000", "", anna); status != 200 {
		t.Errorf("boundary values must be accepted: %d", status)
	}
}

func TestPostsAPI_RenameIsVisibleAndDeletingAnAccountRemovesItsPosts(t *testing.T) {
	srv := newServer(t)
	_, anna := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	_, boris := register(t, srv, "Борис", "b@x.io", "another-pass")

	id := createPost(t, srv, anna, "t")
	call(t, srv, "PUT", "/me", `{"name":"Анна Новая","email":"a@x.io"}`, anna)
	_, body, _ := call(t, srv, "GET", postPath(id), "", boris)
	if a, _ := field(t, body, "author").(map[string]any); a["name"] != "Анна Новая" {
		t.Errorf("author after rename: %s", body)
	}

	call(t, srv, "PUT", postPath(id)+"/like", "", boris)
	if status, _, _ := call(t, srv, "DELETE", "/me", "", anna); status != 204 {
		t.Fatal("cannot delete account")
	}
	if status, _, _ := call(t, srv, "GET", postPath(id), "", boris); status != 404 {
		t.Errorf("post of a deleted account: %d, want 404", status)
	}
}

// Одновременные запросы через настоящий HTTP (запускать с -race).
func TestPostsAPI_ConcurrentLikesAndEdits(t *testing.T) {
	srv := newServer(t)
	_, anna := register(t, srv, "Анна", "a@x.io", "s3cret-pass")
	id := createPost(t, srv, anna, "исходный")

	const likers = 30
	tokens := make([]string, likers)
	for i := range tokens {
		_, tokens[i] = register(t, srv, "Лайкер", fmt.Sprintf("l%d@x.io", i), "likers-pass")
	}

	var wg sync.WaitGroup
	for _, tok := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status, body, _ := call(t, srv, "PUT", postPath(id)+"/like", "", tok); status != 200 {
				t.Errorf("like: %d %s", status, body)
			}
		}()
	}
	wg.Wait()
	if _, body, _ := call(t, srv, "GET", postPath(id), "", anna); field(t, body, "likesCount") != float64(likers) {
		t.Fatalf("likes were lost: %s", body)
	}

	const editors = 12
	var ok, conflict atomic.Int32
	for i := 0; i < editors; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch status, body, _ := call(t, srv, "PUT", postPath(id), editBody(fmt.Sprintf("правка %d", i), 1), anna); status {
			case 200:
				ok.Add(1)
			case 409:
				conflict.Add(1)
			default:
				t.Errorf("edit: %d %s", status, body)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || conflict.Load() != editors-1 {
		t.Fatalf("ok=%d conflict=%d, want 1 and %d", ok.Load(), conflict.Load(), editors-1)
	}
	// Лайки не сбросились правкой.
	if _, body, _ := call(t, srv, "GET", postPath(id), "", anna); field(t, body, "likesCount") != float64(likers) || field(t, body, "version") != float64(2) {
		t.Errorf("final state: %s", body)
	}
}
