package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"webapp/internal/domain"
)

type postEnv struct {
	users *MemoryUserRepository
	posts *MemoryPostRepository
}

func newPostEnv() postEnv {
	users := NewMemoryUserRepository()
	return postEnv{users: users, posts: NewMemoryPostRepository(users)}
}

func (e postEnv) user(t *testing.T, name, email string) int64 {
	t.Helper()
	u, err := e.users.Create(context.Background(), data(name, email), "h")
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func (e postEnv) post(t *testing.T, author int64, title string) domain.Post {
	t.Helper()
	p, err := e.posts.Create(context.Background(), author, domain.PostData{Title: title, Body: "текст"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPosts_CreateAndGet(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")

	p := e.post(t, anna, "Заголовок")
	if p.ID != 1 || p.Version != 1 || p.LikesCount != 0 || p.Author.ID != anna || p.Author.Name != "Анна" {
		t.Fatalf("created = %+v", p)
	}
	if p.CreatedAt.IsZero() || !p.CreatedAt.Equal(p.UpdatedAt) {
		t.Errorf("timestamps = %v / %v", p.CreatedAt, p.UpdatedAt)
	}

	got, err := e.posts.Get(ctx, p.ID)
	if err != nil || got.Title != "Заголовок" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := e.posts.Get(ctx, 99); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("get unknown: %v", err)
	}
	if _, err := e.posts.Create(ctx, 999, domain.PostData{Title: "t", Body: "b"}); err == nil {
		t.Error("post for a nonexistent author was created")
	}
}

func TestPosts_AuthorNameIsLive(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	p := e.post(t, anna, "t")

	_, _ = e.users.Update(ctx, anna, data("Анна Новая", "a@x.io"))
	got, _ := e.posts.Get(ctx, p.ID)
	if got.Author.Name != "Анна Новая" {
		t.Errorf("author name = %q, want the renamed one", got.Author.Name)
	}
}

func TestPosts_ListOrderFilterAndPaging(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")

	for i := 1; i <= 5; i++ { // посты 1..5, чётные у Бориса
		author := anna
		if i%2 == 0 {
			author = boris
		}
		e.post(t, author, fmt.Sprintf("п%d", i))
	}

	titles := func(f domain.PostFilter) string {
		ps, err := e.posts.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, p := range ps {
			s += p.Title + " "
		}
		return s
	}

	if got := titles(domain.PostFilter{Limit: 100}); got != "п5 п4 п3 п2 п1 " {
		t.Errorf("newest first: %q", got)
	}
	if got := titles(domain.PostFilter{Limit: 2}); got != "п5 п4 " {
		t.Errorf("page 1: %q", got)
	}
	if got := titles(domain.PostFilter{Limit: 2, Offset: 2}); got != "п3 п2 " {
		t.Errorf("page 2: %q", got)
	}
	if got := titles(domain.PostFilter{Limit: 2, Offset: 4}); got != "п1 " {
		t.Errorf("last page: %q", got)
	}
	if got := titles(domain.PostFilter{Limit: 2, Offset: 50}); got != "" {
		t.Errorf("past the end: %q", got)
	}
	if got := titles(domain.PostFilter{Limit: 100, AuthorID: &boris}); got != "п4 п2 " {
		t.Errorf("by author: %q", got)
	}

	ps, _ := e.posts.List(ctx, domain.PostFilter{Limit: 100})
	for _, p := range ps {
		if p.Author.Name == "" {
			t.Errorf("post %d has no author name: the list must carry authors", p.ID)
		}
	}
	empty, err := e.posts.List(ctx, domain.PostFilter{Limit: 5, AuthorID: new(int64)})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty list must be a non-nil empty slice, got %#v (%v)", empty, err)
	}
}

func TestPosts_UpdateRules(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")
	p := e.post(t, anna, "старый")
	edit := domain.PostData{Title: "новый", Body: "новый текст"}

	if _, err := e.posts.Update(ctx, 99, anna, edit, 1); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("unknown post: %v", err)
	}
	// Проверка автора идёт раньше версии: посторонний не узнаёт ничего о версиях.
	if _, err := e.posts.Update(ctx, p.ID, boris, edit, 999); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("foreign post: %v", err)
	}
	if _, err := e.posts.Update(ctx, p.ID, anna, edit, 5); !errors.Is(err, domain.ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	if got, _ := e.posts.Get(ctx, p.ID); got.Title != "старый" || got.Version != 1 {
		t.Fatalf("failed updates changed the post: %+v", got)
	}

	time.Sleep(2 * time.Millisecond)
	up, err := e.posts.Update(ctx, p.ID, anna, edit, 1)
	if err != nil || up.Title != "новый" || up.Version != 2 || !up.UpdatedAt.After(up.CreatedAt) {
		t.Fatalf("update = %+v, %v", up, err)
	}
	// Тот же запрос второй раз: версия уже 2, значит это конфликт, а не повторное применение.
	if _, err := e.posts.Update(ctx, p.ID, anna, edit, 1); !errors.Is(err, domain.ErrVersionConflict) {
		t.Errorf("replayed update: %v", err)
	}
}

func TestPosts_DeleteRules(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")
	p := e.post(t, anna, "t")

	if err := e.posts.Delete(ctx, 99, anna); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if err := e.posts.Delete(ctx, p.ID, boris); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("foreign: %v", err)
	}
	if err := e.posts.Delete(ctx, p.ID, anna); err != nil {
		t.Fatalf("own: %v", err)
	}
	if _, err := e.posts.Get(ctx, p.ID); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("still there: %v", err)
	}
}

func TestPosts_LikeIsIdempotentAndReversible(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")
	p := e.post(t, anna, "t")

	for i := 0; i < 3; i++ {
		got, err := e.posts.Like(ctx, p.ID, boris)
		if err != nil || got.LikesCount != 1 {
			t.Fatalf("like #%d: %+v, %v", i+1, got, err)
		}
	}
	if got, _ := e.posts.Like(ctx, p.ID, anna); got.LikesCount != 2 {
		t.Errorf("second user's like: %d", got.LikesCount)
	}
	for i := 0; i < 3; i++ {
		got, err := e.posts.Unlike(ctx, p.ID, boris)
		if err != nil || got.LikesCount != 1 {
			t.Fatalf("unlike #%d: %+v, %v", i+1, got, err)
		}
	}
	if _, err := e.posts.Like(ctx, 99, boris); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("like unknown post: %v", err)
	}
	if _, err := e.posts.Unlike(ctx, 99, boris); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("unlike unknown post: %v", err)
	}
}

func TestPosts_LikeDoesNotBumpVersion(t *testing.T) {
	// Лайк не должен ломать чужое редактирование: версия относится к тексту поста.
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")
	p := e.post(t, anna, "t")

	_, _ = e.posts.Like(ctx, p.ID, boris)
	if _, err := e.posts.Update(ctx, p.ID, anna, domain.PostData{Title: "n", Body: "n"}, 1); err != nil {
		t.Errorf("edit after a like: %v", err)
	}
}

func TestPosts_DeletingAUserRemovesTheirPostsAndLikes(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	boris := e.user(t, "Борис", "b@x.io")
	annas := e.post(t, anna, "Анны")
	boriss := e.post(t, boris, "Бориса")
	_, _ = e.posts.Like(ctx, boriss.ID, anna)

	if err := e.users.Delete(ctx, anna); err != nil {
		t.Fatal(err)
	}
	if _, err := e.posts.Get(ctx, annas.ID); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("deleted user's post survived: %v", err)
	}
	got, err := e.posts.Get(ctx, boriss.ID)
	if err != nil || got.LikesCount != 0 {
		t.Errorf("deleted user's like survived: %+v, %v", got, err)
	}
	if ps, _ := e.posts.List(ctx, domain.PostFilter{Limit: 10}); len(ps) != 1 {
		t.Errorf("list has %d posts, want 1", len(ps))
	}
}

// ---- конкурентность (запускать с -race) ------------------------------------------

func TestPosts_ConcurrentLikesFromDifferentUsersAreNotLost(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	author := e.user(t, "Автор", "author@x.io")
	p := e.post(t, author, "t")

	const n = 100
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = e.user(t, "Лайкер", fmt.Sprintf("u%d@x.io", i))
	}

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.posts.Like(ctx, p.ID, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if got, _ := e.posts.Get(ctx, p.ID); got.LikesCount != n {
		t.Fatalf("likes = %d, want %d: updates were lost", got.LikesCount, n)
	}
}

func TestPosts_ConcurrentLikesFromOneUserCountOnce(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	author := e.user(t, "Автор", "author@x.io")
	fan := e.user(t, "Фанат", "fan@x.io")
	p := e.post(t, author, "t")

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.posts.Like(ctx, p.ID, fan); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if got, _ := e.posts.Get(ctx, p.ID); got.LikesCount != 1 {
		t.Fatalf("likes = %d, want 1", got.LikesCount)
	}
}

func TestPosts_ConcurrentEditsExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	anna := e.user(t, "Анна", "a@x.io")
	p := e.post(t, anna, "исходный")

	const n = 20
	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.posts.Update(ctx, p.ID, anna, domain.PostData{Title: fmt.Sprintf("правка %d", i), Body: "b"}, 1)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, domain.ErrVersionConflict):
				conflicts.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if wins.Load() != 1 || conflicts.Load() != n-1 {
		t.Fatalf("wins=%d conflicts=%d, want 1 and %d", wins.Load(), conflicts.Load(), n-1)
	}
	if got, _ := e.posts.Get(ctx, p.ID); got.Version != 2 {
		t.Errorf("version = %d, want 2", got.Version)
	}
}

func TestPosts_ConcurrentUserDeletionAndPostCreationDoNotDeadlock(t *testing.T) {
	ctx := context.Background()
	e := newPostEnv()
	author := e.user(t, "Автор", "author@x.io")
	for i := 0; i < 50; i++ {
		e.post(t, author, "t")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := 0; i < 20; i++ {
			wg.Add(2)
			go func() { defer wg.Done(); _, _ = e.posts.List(ctx, domain.PostFilter{Limit: 100}) }()
			go func() {
				defer wg.Done()
				victim := e.user(t, "Жертва", fmt.Sprintf("v%d@x.io", i))
				_, _ = e.posts.Create(ctx, victim, domain.PostData{Title: "t", Body: "b"})
				_ = e.users.Delete(ctx, victim)
			}()
		}
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock: posts and users locks are taken in conflicting order")
	}
}
