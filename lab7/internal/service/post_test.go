package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"webapp/internal/domain"
)

// fakePostRepo — mock хранилища постов: считает обращения и запоминает аргументы.
type fakePostRepo struct {
	err error

	calls       int
	lastFilter  domain.PostFilter
	lastData    domain.PostData
	lastVersion int
	lastIDs     [2]int64
}

func (f *fakePostRepo) Create(_ context.Context, authorID int64, d domain.PostData) (domain.Post, error) {
	f.calls++
	f.lastData, f.lastIDs[1] = d, authorID
	return domain.Post{ID: 1, Title: d.Title}, f.err
}

func (f *fakePostRepo) List(_ context.Context, fl domain.PostFilter) ([]domain.Post, error) {
	f.calls++
	f.lastFilter = fl
	return []domain.Post{}, f.err
}

func (f *fakePostRepo) Get(_ context.Context, id int64) (domain.Post, error) {
	f.calls++
	return domain.Post{ID: id}, f.err
}

func (f *fakePostRepo) Update(_ context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error) {
	f.calls++
	f.lastIDs, f.lastData, f.lastVersion = [2]int64{id, authorID}, d, version
	return domain.Post{ID: id, Version: version + 1}, f.err
}

func (f *fakePostRepo) Delete(_ context.Context, id, authorID int64) error {
	f.calls++
	f.lastIDs = [2]int64{id, authorID}
	return f.err
}

func (f *fakePostRepo) Like(_ context.Context, postID, userID int64) (domain.Post, error) {
	f.calls++
	f.lastIDs = [2]int64{postID, userID}
	return domain.Post{ID: postID}, f.err
}

func (f *fakePostRepo) Unlike(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return f.Like(ctx, postID, userID)
}

func TestPostCreate_Validation(t *testing.T) {
	tests := []struct {
		name      string
		in        domain.PostData
		wantField string
	}{
		{"valid", domain.PostData{Title: "Заголовок", Body: "Текст"}, ""},
		{"title 1 char", domain.PostData{Title: "я", Body: "x"}, ""},
		{"title 200 chars", domain.PostData{Title: strings.Repeat("я", 200), Body: "x"}, ""},
		{"title 201 chars", domain.PostData{Title: strings.Repeat("я", 201), Body: "x"}, "title"},
		{"title empty", domain.PostData{Body: "x"}, "title"},
		{"title only spaces", domain.PostData{Title: "  \t ", Body: "x"}, "title"},
		{"body 10000 chars", domain.PostData{Title: "t", Body: strings.Repeat("я", 10_000)}, ""},
		{"body 10001 chars", domain.PostData{Title: "t", Body: strings.Repeat("я", 10_001)}, "body"},
		{"body empty", domain.PostData{Title: "t"}, "body"},
		{"body only spaces", domain.PostData{Title: "t", Body: " \n "}, "body"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakePostRepo{}
			_, err := NewPostService(repo).Create(context.Background(), 7, tc.in)

			if tc.wantField == "" {
				if err != nil || repo.calls != 1 || repo.lastIDs[1] != 7 {
					t.Fatalf("err=%v calls=%d author=%d", err, repo.calls, repo.lastIDs[1])
				}
				return
			}
			var ve *domain.ValidationError
			if !errors.As(err, &ve) || !hasField(ve, tc.wantField) {
				t.Fatalf("error = %v, want validation problem with %q", err, tc.wantField)
			}
			if repo.calls != 0 {
				t.Fatal("repository must not be called when validation fails")
			}
		})
	}
}

func TestPostCreate_TrimsText(t *testing.T) {
	repo := &fakePostRepo{}
	_, _ = NewPostService(repo).Create(context.Background(), 1, domain.PostData{Title: "  Привет ", Body: "\n мир \n"})
	if repo.lastData.Title != "Привет" || repo.lastData.Body != "мир" {
		t.Errorf("stored %+v", repo.lastData)
	}
}

func TestPostList_PaginationRules(t *testing.T) {
	tests := []struct {
		name       string
		in         domain.PostFilter
		wantLimit  int
		wantOffset int
		wantField  string
	}{
		{"defaults", domain.PostFilter{}, DefaultPageSize, 0, ""},
		{"limit 1", domain.PostFilter{Limit: 1}, 1, 0, ""},
		{"limit max", domain.PostFilter{Limit: MaxPageSize}, MaxPageSize, 0, ""},
		{"limit over max", domain.PostFilter{Limit: MaxPageSize + 1}, 0, 0, "limit"},
		{"limit negative", domain.PostFilter{Limit: -1}, 0, 0, "limit"},
		{"offset max", domain.PostFilter{Offset: MaxOffset}, DefaultPageSize, MaxOffset, ""},
		{"offset over max", domain.PostFilter{Offset: MaxOffset + 1}, 0, 0, "offset"},
		{"offset negative", domain.PostFilter{Offset: -1}, 0, 0, "offset"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakePostRepo{}
			_, err := NewPostService(repo).List(context.Background(), tc.in)

			if tc.wantField != "" {
				var ve *domain.ValidationError
				if !errors.As(err, &ve) || !hasField(ve, tc.wantField) || repo.calls != 0 {
					t.Fatalf("err=%v calls=%d", err, repo.calls)
				}
				return
			}
			if err != nil || repo.lastFilter.Limit != tc.wantLimit || repo.lastFilter.Offset != tc.wantOffset {
				t.Fatalf("err=%v filter=%+v", err, repo.lastFilter)
			}
		})
	}
}

// Защита от N+1 на уровне сервиса: сколько бы постов ни вернулось, в хранилище
// уходит ровно одно обращение; авторов оно приносит само (JOIN), а не по запросу на пост.
func TestPostList_IsASingleRepositoryCall(t *testing.T) {
	repo := &fakePostRepo{}
	_, _ = NewPostService(repo).List(context.Background(), domain.PostFilter{Limit: MaxPageSize})
	if repo.calls != 1 {
		t.Errorf("repository calls = %d, want exactly 1", repo.calls)
	}
}

func TestPostUpdate_RequiresVersionAndValidText(t *testing.T) {
	ctx := context.Background()
	good := domain.PostData{Title: "t", Body: "b"}

	for _, v := range []int{0, -1} {
		repo := &fakePostRepo{}
		_, err := NewPostService(repo).Update(ctx, 5, 9, good, v)
		var ve *domain.ValidationError
		if !errors.As(err, &ve) || !hasField(ve, "version") || repo.calls != 0 {
			t.Errorf("version %d: err=%v calls=%d", v, err, repo.calls)
		}
	}

	repo := &fakePostRepo{}
	if _, err := NewPostService(repo).Update(ctx, 5, 9, domain.PostData{}, 3); err == nil || repo.calls != 0 {
		t.Errorf("empty text accepted: err=%v calls=%d", err, repo.calls)
	}

	repo = &fakePostRepo{}
	p, err := NewPostService(repo).Update(ctx, 5, 9, good, 3)
	if err != nil || repo.lastIDs != [2]int64{5, 9} || repo.lastVersion != 3 || p.Version != 4 {
		t.Errorf("err=%v ids=%v version=%d post=%+v", err, repo.lastIDs, repo.lastVersion, p)
	}
}

func TestPostService_PassesRepositoryErrorsThrough(t *testing.T) {
	ctx := context.Background()
	good := domain.PostData{Title: "t", Body: "b"}

	for _, want := range []error{domain.ErrPostNotFound, domain.ErrForbidden, domain.ErrVersionConflict, errors.New("db down")} {
		svc := NewPostService(&fakePostRepo{err: want})

		checks := map[string]error{}
		_, checks["Create"] = svc.Create(ctx, 1, good)
		_, checks["List"] = svc.List(ctx, domain.PostFilter{})
		_, checks["Get"] = svc.Get(ctx, 1)
		_, checks["Update"] = svc.Update(ctx, 1, 1, good, 1)
		checks["Delete"] = svc.Delete(ctx, 1, 1)
		_, checks["Like"] = svc.Like(ctx, 1, 1)
		_, checks["Unlike"] = svc.Unlike(ctx, 1, 1)

		for name, err := range checks {
			if !errors.Is(err, want) {
				t.Errorf("%s: error = %v, want %v", name, err, want)
			}
		}
	}
}

func TestPostService_LikeAndDeleteArguments(t *testing.T) {
	repo := &fakePostRepo{}
	svc := NewPostService(repo)

	_, _ = svc.Like(context.Background(), 11, 22)
	if repo.lastIDs != [2]int64{11, 22} {
		t.Errorf("Like got %v", repo.lastIDs)
	}
	_ = svc.Delete(context.Background(), 33, 44)
	if repo.lastIDs != [2]int64{33, 44} {
		t.Errorf("Delete got %v", repo.lastIDs)
	}
}
