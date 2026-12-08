-- Схема для ЛР 4. Выполняется один раз при первом старте контейнера postgres.
-- В ЛР 6 её заменят полноценные миграции.
CREATE TABLE IF NOT EXISTS users (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL CHECK (char_length(name) BETWEEN 2 AND 100),
    email      TEXT        NOT NULL UNIQUE CHECK (char_length(email) <= 254),
    age        INTEGER     CHECK (age BETWEEN 1 AND 150),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
