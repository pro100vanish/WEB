package domain

import (
	"errors"
	"time"
)

// PostData — изменяемые автором поля поста.
type PostData struct {
	Title string
	Body  string
}

// AuthorRef — краткие сведения об авторе, которые отдаются вместе с постом.
// Они приходят из того же SQL-запроса (JOIN), а не отдельным запросом на каждый пост.
type AuthorRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Post — пост вместе с автором.
type Post struct {
	ID         int64     `json:"id"`
	Title      string    `json:"title"`
	Body       string    `json:"body"`
	Author     AuthorRef `json:"author"`
	LikesCount int       `json:"likesCount"`
	// Version растёт на единицу при каждом изменении. Клиент присылает ту версию,
	// которую прочитал: так сервер замечает, что запись успели изменить (оптимистичная блокировка).
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PostFilter — параметры списка постов.
type PostFilter struct {
	AuthorID *int64 // nil — посты всех авторов
	Limit    int
	Offset   int
}

var (
	ErrPostNotFound    = errors.New("post not found")
	ErrForbidden       = errors.New("forbidden")
	ErrVersionConflict = errors.New("version conflict")
)
