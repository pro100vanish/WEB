package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"webapp/internal/domain"
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	// MaxOffset ограничивает глубину страниц. OFFSET N заставляет базу прочитать и
	// выбросить N строк, поэтому глубокие страницы медленны даже с индексом
	// (замеры в README, ЛР 7). Для обхода всей ленты нужна пагинация по курсору.
	MaxOffset = 10_000

	maxTitleLen = 200
	maxBodyLen  = 10_000
)

// PostRepository — то, что сервису нужно от хранилища постов.
//
// Update, Delete и Like меняют данные и должны быть атомарными: реализация обязана
// выполнять их целиком или не выполнять вовсе, даже при одновременных запросах.
type PostRepository interface {
	Create(ctx context.Context, authorID int64, d domain.PostData) (domain.Post, error)
	// List возвращает посты вместе с авторами за ОДНО обращение к хранилищу (без N+1).
	List(ctx context.Context, f domain.PostFilter) ([]domain.Post, error)
	Get(ctx context.Context, id int64) (domain.Post, error)
	// Update применяется, только если версия записи совпала с version.
	// Ошибки: ErrPostNotFound, ErrForbidden (пост чужой), ErrVersionConflict.
	Update(ctx context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error)
	// Delete удаляет пост автора. Ошибки: ErrPostNotFound, ErrForbidden.
	Delete(ctx context.Context, id, authorID int64) error
	// Like и Unlike идемпотентны: повторный вызов не меняет счётчик.
	Like(ctx context.Context, postID, userID int64) (domain.Post, error)
	Unlike(ctx context.Context, postID, userID int64) (domain.Post, error)
}

type PostService struct {
	repo PostRepository
}

func NewPostService(repo PostRepository) *PostService {
	return &PostService{repo: repo}
}

func (s *PostService) Create(ctx context.Context, authorID int64, d domain.PostData) (domain.Post, error) {
	if fields := validatePost(&d); len(fields) > 0 {
		return domain.Post{}, &domain.ValidationError{Fields: fields}
	}
	return s.repo.Create(ctx, authorID, d)
}

func (s *PostService) List(ctx context.Context, f domain.PostFilter) ([]domain.Post, error) {
	if f.Limit == 0 {
		f.Limit = DefaultPageSize
	}

	var fields []domain.FieldError
	if f.Limit < 1 || f.Limit > MaxPageSize {
		fields = append(fields, domain.FieldError{Field: "limit", Message: "must be between 1 and 100"})
	}
	if f.Offset < 0 || f.Offset > MaxOffset {
		fields = append(fields, domain.FieldError{Field: "offset", Message: "must be between 0 and 10000"})
	}
	if len(fields) > 0 {
		return nil, &domain.ValidationError{Fields: fields}
	}
	return s.repo.List(ctx, f)
}

func (s *PostService) Get(ctx context.Context, id int64) (domain.Post, error) {
	return s.repo.Get(ctx, id)
}

func (s *PostService) Update(ctx context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error) {
	fields := validatePost(&d)
	if version < 1 {
		fields = append(fields, domain.FieldError{Field: "version", Message: "is required: send the version you read (1 or more)"})
	}
	if len(fields) > 0 {
		return domain.Post{}, &domain.ValidationError{Fields: fields}
	}
	return s.repo.Update(ctx, id, authorID, d, version)
}

func (s *PostService) Delete(ctx context.Context, id, authorID int64) error {
	return s.repo.Delete(ctx, id, authorID)
}

func (s *PostService) Like(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return s.repo.Like(ctx, postID, userID)
}

func (s *PostService) Unlike(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return s.repo.Unlike(ctx, postID, userID)
}

// validatePost проверяет поля и обрезает пробелы по краям.
func validatePost(d *domain.PostData) []domain.FieldError {
	var fields []domain.FieldError

	d.Title = strings.TrimSpace(d.Title)
	if n := utf8.RuneCountInString(d.Title); n < 1 || n > maxTitleLen {
		fields = append(fields, domain.FieldError{Field: "title", Message: "must be between 1 and 200 characters"})
	} else if hasNUL(d.Title) {
		fields = append(fields, domain.FieldError{Field: "title", Message: nulMessage})
	}
	d.Body = strings.TrimSpace(d.Body)
	if n := utf8.RuneCountInString(d.Body); n < 1 || n > maxBodyLen {
		fields = append(fields, domain.FieldError{Field: "body", Message: "must be between 1 and 10000 characters"})
	} else if hasNUL(d.Body) {
		fields = append(fields, domain.FieldError{Field: "body", Message: nulMessage})
	}
	return fields
}
