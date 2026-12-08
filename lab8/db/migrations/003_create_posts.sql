-- Посты и лайки (ЛР 7).
--
-- version нужен для оптимистичной блокировки: при редактировании клиент присылает
-- версию, которую прочитал, и изменение применяется, только если запись с тех пор
-- никто не менял.
--
-- likes_count — денормализованный счётчик: список постов не пересчитывает лайки
-- через COUNT(*) на каждый запрос. Обновляется в той же транзакции, что и post_likes.
CREATE TABLE posts (
    id          BIGSERIAL   PRIMARY KEY,
    author_id   BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title       TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    body        TEXT        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 10000),
    likes_count INTEGER     NOT NULL DEFAULT 0 CHECK (likes_count >= 0),
    version     INTEGER     NOT NULL DEFAULT 1,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Первичный ключ (post_id, user_id) одновременно запрещает лайкнуть пост дважды.
CREATE TABLE post_likes (
    post_id    BIGINT      NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (post_id, user_id)
);
