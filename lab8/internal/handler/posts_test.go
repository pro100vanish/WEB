package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"webapp/internal/domain"
)

// stubPosts — mock сервиса постов: заданный результат + запись аргументов вызова.
type stubPosts struct {
	post  domain.Post
	posts []domain.Post
	err   error

	calls       int
	method      string
	gotAuthor   int64
	gotID       int64
	gotData     domain.PostData
	gotVersion  int
	gotFilter   domain.PostFilter
	gotLikeUser int64
}

func (s *stubPosts) rec(m string) { s.calls++; s.method = m }

func (s *stubPosts) Create(_ context.Context, authorID int64, d domain.PostData) (domain.Post, error) {
	s.rec("Create")
	s.gotAuthor, s.gotData = authorID, d
	return s.post, s.err
}

func (s *stubPosts) List(_ context.Context, f domain.PostFilter) ([]domain.Post, error) {
	s.rec("List")
	s.gotFilter = f
	return s.posts, s.err
}

func (s *stubPosts) Get(_ context.Context, id int64) (domain.Post, error) {
	s.rec("Get")
	s.gotID = id
	return s.post, s.err
}

func (s *stubPosts) Update(_ context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error) {
	s.rec("Update")
	s.gotID, s.gotAuthor, s.gotData, s.gotVersion = id, authorID, d, version
	return s.post, s.err
}

func (s *stubPosts) Delete(_ context.Context, id, authorID int64) error {
	s.rec("Delete")
	s.gotID, s.gotAuthor = id, authorID
	return s.err
}

func (s *stubPosts) Like(_ context.Context, postID, userID int64) (domain.Post, error) {
	s.rec("Like")
	s.gotID, s.gotLikeUser = postID, userID
	return s.post, s.err
}

func (s *stubPosts) Unlike(_ context.Context, postID, userID int64) (domain.Post, error) {
	s.rec("Unlike")
	s.gotID, s.gotLikeUser = postID, userID
	return s.post, s.err
}

func postsServer(p *stubPosts) (*stubService, http.Handler) {
	u := newStub()
	return u, New(u, p)
}

var postRoutes = []struct{ method, path, body string }{
	{"POST", "/posts", `{"title":"t","body":"b"}`},
	{"GET", "/posts", ""},
	{"GET", "/posts/1", ""},
	{"PUT", "/posts/1", `{"title":"t","body":"b","version":1}`},
	{"DELETE", "/posts/1", ""},
	{"PUT", "/posts/1/like", ""},
	{"DELETE", "/posts/1/like", ""},
}

func TestPostRoutes_AllRequireAToken(t *testing.T) {
	for _, rt := range postRoutes {
		p := &stubPosts{}
		_, h := postsServer(p)
		assertUnauthorized(t, request(h, rt.method, rt.path, rt.body), "missing_token", rt.method+" "+rt.path)
		if p.calls != 0 {
			t.Errorf("%s %s: service called without a token", rt.method, rt.path)
		}
	}
	for _, rt := range postRoutes {
		p := &stubPosts{}
		u, h := postsServer(p)
		u.authErr = domain.ErrInvalidToken
		assertUnauthorized(t, authed(h, rt.method, rt.path, rt.body), "invalid_token", rt.method+" "+rt.path)
		if p.calls != 0 {
			t.Errorf("%s %s: service called with an invalid token", rt.method, rt.path)
		}
	}
}

func TestPostRoutes_AbsentWhenNoPostService(t *testing.T) {
	h := New(newStub(), nil)
	if rec := authed(h, "GET", "/posts", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestPostErrorMapping(t *testing.T) {
	validation := &domain.ValidationError{Fields: []domain.FieldError{{Field: "title", Message: "bad"}}}
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{domain.ErrPostNotFound, 404, "post_not_found"},
		{domain.ErrForbidden, 403, "forbidden"},
		{domain.ErrVersionConflict, 409, "version_conflict"},
		{validation, 400, "validation_failed"},
		{errors.New("pq: connection to 10.1.1.1 refused"), 500, "internal_error"},
	}
	for _, tc := range tests {
		p := &stubPosts{err: tc.err}
		_, h := postsServer(p)
		rec := authed(h, "PUT", "/posts/1", `{"title":"t","body":"b","version":1}`)

		if rec.Code != tc.wantStatus {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.wantStatus)
			continue
		}
		if e := decodeErr(t, rec); e.Error.Code != tc.wantCode {
			t.Errorf("%v: code = %q, want %q", tc.err, e.Error.Code, tc.wantCode)
		}
		if tc.wantStatus == 500 && strings.Contains(rec.Body.String(), "10.1.1.1") {
			t.Error("internal details leaked")
		}
	}
}

func TestPostCreate_UsesTheTokenIdentityAndIgnoresAuthorInBody(t *testing.T) {
	p := &stubPosts{post: domain.Post{ID: 12}}
	u, h := postsServer(p)
	u.authID = 9

	rec := authed(h, "POST", "/posts", `{"title":"Привет","body":"Мир"}`)
	if rec.Code != http.StatusCreated || rec.Header().Get("Location") != "/posts/12" {
		t.Fatalf("status %d, Location %q, body %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if p.gotAuthor != 9 || p.gotData.Title != "Привет" || p.gotData.Body != "Мир" {
		t.Errorf("service got author=%d data=%+v", p.gotAuthor, p.gotData)
	}

	// Подставить чужого автора через тело нельзя: такого поля нет, запрос отклоняется.
	p.calls = 0
	for _, body := range []string{
		`{"title":"t","body":"b","author_id":2}`,
		`{"title":"t","body":"b","author":{"id":2}}`,
	} {
		if rec := authed(h, "POST", "/posts", body); rec.Code != 400 || p.calls != 0 {
			t.Errorf("%s: status %d, calls %d", body, rec.Code, p.calls)
		}
	}
}

func TestPostUpdate_PassesVersionIdAndAuthor(t *testing.T) {
	p := &stubPosts{post: domain.Post{ID: 5, Version: 4}}
	u, h := postsServer(p)
	u.authID = 9

	rec := authed(h, "PUT", "/posts/5", `{"title":"Т","body":"Б","version":3}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if p.gotID != 5 || p.gotAuthor != 9 || p.gotVersion != 3 || p.gotData.Title != "Т" {
		t.Errorf("service got id=%d author=%d version=%d data=%+v", p.gotID, p.gotAuthor, p.gotVersion, p.gotData)
	}
}

func TestPostUpdate_MissingVersionIsPassedAsZeroSoTheServiceRejectsIt(t *testing.T) {
	p := &stubPosts{}
	_, h := postsServer(p)
	authed(h, "PUT", "/posts/5", `{"title":"Т","body":"Б"}`)
	if p.calls != 1 || p.gotVersion != 0 {
		t.Errorf("calls=%d version=%d", p.calls, p.gotVersion)
	}
}

func TestPostList_QueryParsing(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		p := &stubPosts{posts: []domain.Post{}}
		_, h := postsServer(p)
		rec := authed(h, "GET", "/posts", "")
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("status %d body %q", rec.Code, rec.Body)
		}
		if p.gotFilter.AuthorID != nil || p.gotFilter.Limit != 0 || p.gotFilter.Offset != 0 {
			t.Errorf("filter = %+v", p.gotFilter)
		}
	})

	t.Run("all parameters", func(t *testing.T) {
		p := &stubPosts{}
		_, h := postsServer(p)
		authed(h, "GET", "/posts?author_id=3&limit=5&offset=10", "")
		f := p.gotFilter
		if f.AuthorID == nil || *f.AuthorID != 3 || f.Limit != 5 || f.Offset != 10 {
			t.Errorf("filter = %+v", f)
		}
	})

	bad := map[string]string{
		"author_id=abc":    "author_id",
		"author_id=0":      "author_id",
		"author_id=-4":     "author_id",
		"limit=ten":        "limit",
		"offset=1.5":       "offset",
		"limit=&offset=zz": "offset",
	}
	for q, field := range bad {
		p := &stubPosts{}
		_, h := postsServer(p)
		rec := authed(h, "GET", "/posts?"+q, "")
		e := decodeErr(t, rec)
		if rec.Code != 400 || e.Error.Code != "validation_failed" || len(e.Error.Details) == 0 || e.Error.Details[0].Field != field || p.calls != 0 {
			t.Errorf("?%s: status %d, %+v, calls %d", q, rec.Code, e.Error, p.calls)
		}
	}
}

func TestPostLikeRoutesAndDelete(t *testing.T) {
	p := &stubPosts{post: domain.Post{ID: 7, LikesCount: 3}}
	u, h := postsServer(p)
	u.authID = 4

	for _, tc := range []struct{ method, want string }{{"PUT", "Like"}, {"DELETE", "Unlike"}} {
		rec := authed(h, tc.method, "/posts/7/like", "")
		if rec.Code != 200 || p.method != tc.want || p.gotID != 7 || p.gotLikeUser != 4 {
			t.Errorf("%s: status %d, method %s, id %d, user %d", tc.method, rec.Code, p.method, p.gotID, p.gotLikeUser)
		}
		if e := decodeBody(t, rec); e["likesCount"] != float64(3) {
			t.Errorf("response = %v", e)
		}
	}

	rec := authed(h, "DELETE", "/posts/7", "")
	if rec.Code != 204 || rec.Body.Len() != 0 || p.method != "Delete" || p.gotAuthor != 4 {
		t.Errorf("delete: status %d body %q method %s author %d", rec.Code, rec.Body, p.method, p.gotAuthor)
	}
}

func TestPostRoutes_RejectBadIDsWithoutCallingTheService(t *testing.T) {
	for _, id := range []string{"abc", "0", "-1", "99999999999999999999"} {
		for _, rt := range []struct{ method, suffix, body string }{
			{"GET", "", ""}, {"PUT", "", `{"title":"t","body":"b","version":1}`}, {"DELETE", "", ""},
			{"PUT", "/like", ""}, {"DELETE", "/like", ""},
		} {
			p := &stubPosts{}
			_, h := postsServer(p)
			rec := authed(h, rt.method, "/posts/"+id+rt.suffix, rt.body)
			if rec.Code != 400 || decodeErr(t, rec).Error.Code != "invalid_id" || p.calls != 0 {
				t.Errorf("%s /posts/%s%s: status %d, calls %d", rt.method, id, rt.suffix, rec.Code, p.calls)
			}
		}
	}
}
