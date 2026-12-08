-- Тестовые данные для ЛР 7: 2 000 пользователей, 200 000 постов, около 300 000 лайков.
-- Запуск: psql "$DATABASE_URL" -f db/seed.sql   (схема уже должна быть создана миграциями)
-- setseed делает данные воспроизводимыми: у всех получатся одинаковые планы.
SELECT setseed(0.42);

INSERT INTO users (name, email, age, password_hash)
SELECT 'User ' || g, 'seed.user' || g || '@example.com', 18 + (g % 60), ''
FROM generate_series(1, 2000) AS g;

INSERT INTO posts (author_id, title, body, created_at, updated_at)
SELECT (SELECT min(id) FROM users WHERE email LIKE 'seed.user%') + (random() * 1999)::int,
       'Post ' || g,
       'Body of post ' || g,
       now() - (g || ' seconds')::interval,
       now() - (g || ' seconds')::interval
FROM generate_series(1, 200000) AS g;

INSERT INTO post_likes (post_id, user_id)
SELECT DISTINCT
       (SELECT min(id) FROM posts) + (random() * 199999)::int,
       (SELECT min(id) FROM users WHERE email LIKE 'seed.user%') + (random() * 1999)::int
FROM generate_series(1, 300000);

UPDATE posts p SET likes_count = c.n
FROM (SELECT post_id, count(*) AS n FROM post_likes GROUP BY post_id) AS c
WHERE c.post_id = p.id;

ANALYZE;
