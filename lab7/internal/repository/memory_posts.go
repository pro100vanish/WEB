package repository

import (
	"context"
	"sort"
	"sync"
	"time"

	"webapp/internal/domain"
)

// MemoryPostRepository хранит посты в памяти. Автор подставляется из репозитория
// пользователей в момент чтения, поэтому смена имени сразу видна во всех постах,
// а удаление пользователя удаляет его посты (как ON DELETE CASCADE в PostgreSQL).
type MemoryPostRepository struct {
	mu     sync.Mutex // порядок блокировок: posts.mu, затем users.mu
	users  *MemoryUserRepository
	nextID int64
	posts  map[int64]*memPost
}

type memPost struct {
	domain.Post
	likedBy map[int64]struct{}
}

func NewMemoryPostRepository(users *MemoryUserRepository) *MemoryPostRepository {
	r := &MemoryPostRepository{users: users, nextID: 1, posts: make(map[int64]*memPost)}
	users.OnDelete(r.deleteByAuthor)
	return r
}

func (r *MemoryPostRepository) deleteByAuthor(userID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, p := range r.posts {
		if p.Author.ID == userID {
			delete(r.posts, id)
		} else {
			delete(p.likedBy, userID)
			p.LikesCount = len(p.likedBy)
		}
	}
}

// view возвращает копию поста с актуальным именем автора. Вызывать под r.mu.
func (r *MemoryPostRepository) view(ctx context.Context, p *memPost) (domain.Post, error) {
	author, err := r.users.Get(ctx, p.Author.ID)
	if err != nil {
		return domain.Post{}, err
	}
	out := p.Post
	out.Author.Name = author.Name
	return out, nil
}

func (r *MemoryPostRepository) Create(ctx context.Context, authorID int64, d domain.PostData) (domain.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.users.Get(ctx, authorID); err != nil {
		return domain.Post{}, err
	}
	now := time.Now().UTC()
	p := &memPost{
		Post: domain.Post{
			ID: r.nextID, Title: d.Title, Body: d.Body,
			Author:  domain.AuthorRef{ID: authorID},
			Version: 1, CreatedAt: now, UpdatedAt: now,
		},
		likedBy: map[int64]struct{}{},
	}
	r.posts[p.ID] = p
	r.nextID++
	return r.view(ctx, p)
}

func (r *MemoryPostRepository) List(ctx context.Context, f domain.PostFilter) ([]domain.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	matched := make([]*memPost, 0, len(r.posts))
	for _, p := range r.posts {
		if f.AuthorID == nil || p.Author.ID == *f.AuthorID {
			matched = append(matched, p)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID > matched[j].ID
	})

	start := min(f.Offset, len(matched))
	end := len(matched)
	if f.Limit > 0 {
		end = min(start+f.Limit, len(matched))
	}

	out := make([]domain.Post, 0, end-start)
	for _, p := range matched[start:end] {
		v, err := r.view(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (r *MemoryPostRepository) Get(ctx context.Context, id int64) (domain.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.posts[id]
	if !ok {
		return domain.Post{}, domain.ErrPostNotFound
	}
	return r.view(ctx, p)
}

func (r *MemoryPostRepository) Update(ctx context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.posts[id]
	if !ok {
		return domain.Post{}, domain.ErrPostNotFound
	}
	if p.Author.ID != authorID {
		return domain.Post{}, domain.ErrForbidden
	}
	if p.Version != version {
		return domain.Post{}, domain.ErrVersionConflict
	}
	p.Title, p.Body = d.Title, d.Body
	p.Version++
	p.UpdatedAt = time.Now().UTC()
	return r.view(ctx, p)
}

func (r *MemoryPostRepository) Delete(_ context.Context, id, authorID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.posts[id]
	if !ok {
		return domain.ErrPostNotFound
	}
	if p.Author.ID != authorID {
		return domain.ErrForbidden
	}
	delete(r.posts, id)
	return nil
}

func (r *MemoryPostRepository) Like(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return r.setLike(ctx, postID, userID, true)
}

func (r *MemoryPostRepository) Unlike(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return r.setLike(ctx, postID, userID, false)
}

func (r *MemoryPostRepository) setLike(ctx context.Context, postID, userID int64, liked bool) (domain.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.posts[postID]
	if !ok {
		return domain.Post{}, domain.ErrPostNotFound
	}
	if liked {
		p.likedBy[userID] = struct{}{}
	} else {
		delete(p.likedBy, userID)
	}
	p.LikesCount = len(p.likedBy) // счётчик не может разойтись с множеством лайков
	return r.view(ctx, p)
}
