package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"webapp/internal/domain"
)

// ---- SQL ---------------------------------------------------------------------
//
// Весь SQL собран в константы: так видно, какие именно запросы уходят в базу,
// и их можно проверить в psql (см. db/explain.sql). Значения передаются только
// через $1, $2, … и никогда не склеиваются с текстом запроса.

// postColumns — пост вместе с автором. Автор приходит тем же запросом (JOIN),
// поэтому список из N постов стоит одного обращения к базе, а не N+1.
const postColumns = `p.id, p.author_id, u.name, p.title, p.body, p.likes_count, p.version, p.created_at, p.updated_at`

const (
	sqlGetPost = `SELECT ` + postColumns + `
FROM posts p JOIN users u ON u.id = p.author_id
WHERE p.id = $1`

	// Порядок сортировки совпадает с индексами idx_posts_created и idx_posts_author_created
	// (миграция 004): база читает первые LIMIT записей индекса и не сортирует всю таблицу.
	sqlListPosts = `SELECT ` + postColumns + `
FROM posts p JOIN users u ON u.id = p.author_id
ORDER BY p.created_at DESC, p.id DESC
LIMIT $1 OFFSET $2`

	sqlListPostsByAuthor = `SELECT ` + postColumns + `
FROM posts p JOIN users u ON u.id = p.author_id
WHERE p.author_id = $1
ORDER BY p.created_at DESC, p.id DESC
LIMIT $2 OFFSET $3`

	sqlInsertPost = `WITH p AS (
    INSERT INTO posts (author_id, title, body) VALUES ($1, $2, $3) RETURNING *
)
SELECT ` + postColumns + `
FROM p JOIN users u ON u.id = p.author_id`

	// Оптимистичная блокировка: изменение применяется, только если запись принадлежит
	// автору И её версия всё ещё та, которую клиент прочитал. Проверка и запись — один
	// атомарный оператор, поэтому между ними никто не успеет вклиниться.
	sqlUpdatePost = `WITH p AS (
    UPDATE posts
       SET title = $4, body = $5, version = version + 1, updated_at = now()
     WHERE id = $1 AND author_id = $2 AND version = $3
    RETURNING *
)
SELECT ` + postColumns + `
FROM p JOIN users u ON u.id = p.author_id`

	// Нужен только для того, чтобы объяснить, ПОЧЕМУ обновление не сработало.
	sqlPostOwnerVersion = `SELECT author_id, version FROM posts WHERE id = $1`

	sqlDeletePost = `DELETE FROM posts WHERE id = $1 AND author_id = $2`

	// Лайк = две записи, которые должны произойти вместе (транзакция):
	// строка в post_likes и +1 к счётчику в posts.
	sqlInsertLike = `INSERT INTO post_likes (post_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	sqlDeleteLike = `DELETE FROM post_likes WHERE post_id = $1 AND user_id = $2`

	// Счётчик меняется самой базой («likes_count + 1»), а не «прочитали, прибавили в
	// Go, записали»: при одновременных лайках второй вариант теряет обновления.
	sqlIncLikes = `UPDATE posts SET likes_count = likes_count + 1 WHERE id = $1`
	sqlDecLikes = `UPDATE posts SET likes_count = likes_count - 1 WHERE id = $1`
)

// ---- репозиторий -------------------------------------------------------------

// PostgresPostRepository хранит посты в PostgreSQL.
type PostgresPostRepository struct {
	db *sql.DB
}

func NewPostgresPostRepository(db *sql.DB) *PostgresPostRepository {
	return &PostgresPostRepository{db: db}
}

func scanPost(row rowScanner) (domain.Post, error) {
	var p domain.Post
	err := row.Scan(&p.ID, &p.Author.ID, &p.Author.Name, &p.Title, &p.Body,
		&p.LikesCount, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// mapPostError переводит ошибки базы в ошибки предметной области.
func mapPostError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrPostNotFound
	}
	// 23503 — foreign_key_violation: ссылка на несуществующий пост (или автора).
	var withState interface{ SQLState() string }
	if errors.As(err, &withState) && withState.SQLState() == "23503" {
		return domain.ErrPostNotFound
	}
	return err
}

func postErr(op string, err error) error {
	if mapped := mapPostError(err); mapped != err {
		return mapped
	}
	return fmt.Errorf("%s: %w", op, err)
}

func (r *PostgresPostRepository) Create(ctx context.Context, authorID int64, d domain.PostData) (domain.Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, sqlInsertPost, authorID, d.Title, d.Body))
	if err != nil {
		return domain.Post{}, postErr("create post", err)
	}
	return p, nil
}

func (r *PostgresPostRepository) List(ctx context.Context, f domain.PostFilter) ([]domain.Post, error) {
	var (
		rows *sql.Rows
		err  error
	)
	// Два отдельных запроса вместо «WHERE ($1 IS NULL OR author_id = $1)»: такой
	// универсальный фильтр мешает планировщику использовать индекс по автору.
	if f.AuthorID != nil {
		rows, err = r.db.QueryContext(ctx, sqlListPostsByAuthor, *f.AuthorID, f.Limit, f.Offset)
	} else {
		rows, err = r.db.QueryContext(ctx, sqlListPosts, f.Limit, f.Offset)
	}
	if err != nil {
		return nil, fmt.Errorf("list posts: %w", err)
	}
	defer rows.Close()

	posts := []domain.Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, fmt.Errorf("scan post: %w", err)
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list posts: %w", err)
	}
	return posts, nil
}

func (r *PostgresPostRepository) Get(ctx context.Context, id int64) (domain.Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, sqlGetPost, id))
	if err != nil {
		return domain.Post{}, postErr("get post", err)
	}
	return p, nil
}

func (r *PostgresPostRepository) Update(ctx context.Context, id, authorID int64, d domain.PostData, version int) (domain.Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, sqlUpdatePost, id, authorID, version, d.Title, d.Body))
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Post{}, postErr("update post", err)
	}
	// Ни одна строка не подошла. Выясняем причину в порядке: нет поста → чужой пост → устаревшая версия.
	// (Проверка автора идёт раньше версии, чтобы посторонний ничего не узнал о версиях чужих постов.)
	var owner int64
	var current int
	switch err := r.db.QueryRowContext(ctx, sqlPostOwnerVersion, id).Scan(&owner, &current); {
	case errors.Is(err, sql.ErrNoRows):
		return domain.Post{}, domain.ErrPostNotFound
	case err != nil:
		return domain.Post{}, fmt.Errorf("update post: diagnose: %w", err)
	case owner != authorID:
		return domain.Post{}, domain.ErrForbidden
	default:
		return domain.Post{}, domain.ErrVersionConflict
	}
}

func (r *PostgresPostRepository) Delete(ctx context.Context, id, authorID int64) error {
	res, err := r.db.ExecContext(ctx, sqlDeletePost, id, authorID)
	if err != nil {
		return fmt.Errorf("delete post: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete post: %w", err)
	}
	if n == 1 {
		return nil
	}
	var owner int64
	var version int
	switch err := r.db.QueryRowContext(ctx, sqlPostOwnerVersion, id).Scan(&owner, &version); {
	case errors.Is(err, sql.ErrNoRows):
		return domain.ErrPostNotFound
	case err != nil:
		return fmt.Errorf("delete post: diagnose: %w", err)
	default:
		return domain.ErrForbidden
	}
}

// Like ставит лайк. Две записи (строка лайка и счётчик) выполняются в одной
// транзакции: либо обе, либо ни одной, иначе счётчик разошёлся бы с таблицей лайков.
//
// Идемпотентность и конкурентность:
//   - повторный лайк того же пользователя: ON CONFLICT DO NOTHING вставляет 0 строк,
//     и счётчик не трогаем;
//   - два одновременных лайка одного пользователя: второй INSERT ждёт первого
//     (уникальный ключ), затем тоже вставляет 0 строк;
//   - лайки разных пользователей одному посту: UPDATE строки поста выполняются по
//     очереди (блокировка строки), каждый прибавляет единицу, ни один не теряется.
func (r *PostgresPostRepository) Like(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return r.setLike(ctx, postID, userID, true)
}

// Unlike убирает лайк симметрично Like.
func (r *PostgresPostRepository) Unlike(ctx context.Context, postID, userID int64) (domain.Post, error) {
	return r.setLike(ctx, postID, userID, false)
}

// setLike выбирает одну из двух пар запросов. SQL здесь всегда константа: условие
// выбирает между готовыми запросами, а не собирает текст запроса (см. sql_safety_test.go).
func (r *PostgresPostRepository) setLike(ctx context.Context, postID, userID int64, liked bool) (domain.Post, error) {
	var post domain.Post
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		var (
			res sql.Result
			err error
		)
		if liked {
			res, err = tx.ExecContext(ctx, sqlInsertLike, postID, userID)
		} else {
			res, err = tx.ExecContext(ctx, sqlDeleteLike, postID, userID)
		}
		if err != nil {
			return postErr("change like", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("change like: %w", err)
		}
		if n == 1 { // лайк действительно появился/исчез
			if liked {
				_, err = tx.ExecContext(ctx, sqlIncLikes, postID)
			} else {
				_, err = tx.ExecContext(ctx, sqlDecLikes, postID)
			}
			if err != nil {
				return fmt.Errorf("update likes counter: %w", err)
			}
		}
		// Читаем в той же транзакции: видим собственные изменения. Если поста нет,
		// это даст ErrNoRows → ErrPostNotFound.
		post, err = scanPost(tx.QueryRowContext(ctx, sqlGetPost, postID))
		if err != nil {
			return postErr("read post", err)
		}
		return nil
	})
	if err != nil {
		return domain.Post{}, err
	}
	return post, nil
}

// inTx выполняет fn в транзакции: Commit при успехе, Rollback при любой ошибке или панике.
func inTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil) // уровень изоляции по умолчанию: READ COMMITTED
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() // после Commit ничего не делает

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
