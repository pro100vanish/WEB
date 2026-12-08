package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"webapp/internal/domain"
)

// PostgresUserRepository работает через стандартный database/sql. Драйвер
// (pgx) подключается в cmd/server, поэтому сам пакет от него не зависит.
//
// Все запросы параметризованы ($1, $2 …): значения никогда не склеиваются
// со строкой запроса, это и есть защита от SQL-инъекций.
type PostgresUserRepository struct {
	db *sql.DB
}

func NewPostgresUserRepository(db *sql.DB) *PostgresUserRepository {
	return &PostgresUserRepository{db: db}
}

const userColumns = "id, name, email, age, created_at"

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (domain.User, error) {
	var (
		u   domain.User
		age sql.NullInt32
	)
	if err := row.Scan(&u.ID, &u.Name, &u.Email, &age, &u.CreatedAt); err != nil {
		return domain.User{}, err
	}
	if age.Valid {
		v := int(age.Int32)
		u.Age = &v
	}
	return u, nil
}

// mapError переводит ошибки БД в ошибки предметной области.
func mapError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	// 23505 — unique_violation. Проверяем через интерфейс, чтобы не
	// импортировать драйвер (его ошибки имеют метод SQLState).
	var withState interface{ SQLState() string }
	if errors.As(err, &withState) && withState.SQLState() == "23505" {
		return domain.ErrEmailTaken
	}
	return err
}

func (r *PostgresUserRepository) Create(ctx context.Context, d domain.UserData, passwordHash string) (domain.User, error) {
	row := r.db.QueryRowContext(ctx,
		`INSERT INTO users (name, email, age, password_hash) VALUES ($1, $2, $3, $4) RETURNING `+userColumns,
		d.Name, d.Email, d.Age, passwordHash)
	u, err := scanUser(row)
	if err != nil {
		return domain.User{}, wrapIfUnknown("create user", err)
	}
	return u, nil
}

// FindAccountByEmail возвращает пользователя вместе с хешем пароля (для входа).
func (r *PostgresUserRepository) FindAccountByEmail(ctx context.Context, email string) (domain.Account, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+`, password_hash FROM users WHERE email = $1`, email)

	var (
		acc domain.Account
		age sql.NullInt32
	)
	u := &acc.User
	if err := row.Scan(&u.ID, &u.Name, &u.Email, &age, &u.CreatedAt, &acc.PasswordHash); err != nil {
		return domain.Account{}, wrapIfUnknown("find account", err)
	}
	if age.Valid {
		v := int(age.Int32)
		u.Age = &v
	}
	return acc, nil
}

func (r *PostgresUserRepository) List(ctx context.Context) ([]domain.User, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := []domain.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

func (r *PostgresUserRepository) Get(ctx context.Context, id int64) (domain.User, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	u, err := scanUser(row)
	if err != nil {
		return domain.User{}, wrapIfUnknown("get user", err)
	}
	return u, nil
}

func (r *PostgresUserRepository) Update(ctx context.Context, id int64, d domain.UserData) (domain.User, error) {
	row := r.db.QueryRowContext(ctx,
		`UPDATE users SET name = $2, email = $3, age = $4 WHERE id = $1 RETURNING `+userColumns,
		id, d.Name, d.Email, d.Age)
	u, err := scanUser(row)
	if err != nil {
		return domain.User{}, wrapIfUnknown("update user", err)
	}
	return u, nil
}

func (r *PostgresUserRepository) Delete(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// wrapIfUnknown возвращает доменную ошибку как есть, а остальные
// оборачивает контекстом операции.
func wrapIfUnknown(op string, err error) error {
	mapped := mapError(err)
	if mapped != err {
		return mapped
	}
	return fmt.Errorf("%s: %w", op, err)
}
