-- Анализ запросов для ЛР 7. Выполнять на базе с тестовыми данными:
--   psql "$DATABASE_URL" -f db/seed.sql        (один раз)
--   psql "$DATABASE_URL" -f db/explain.sql
--
-- EXPLAIN показывает план, который ВЫБЕРЕТ база; ANALYZE выполняет запрос и добавляет
-- реальное время и число строк; BUFFERS — сколько страниц памяти/диска прочитано.
-- Что искать в плане:
--   Seq Scan                 — читается вся таблица (на больших таблицах это плохо);
--   Index Scan / Bitmap ...  — используется индекс;
--   Sort                     — отдельная сортировка (индекс с нужным порядком её убирает);
--   actual time / rows       — реальное время и число строк на каждом шаге.

\echo '=== 1. Лента автора: WHERE author_id = ... ORDER BY created_at DESC LIMIT 20'
EXPLAIN (ANALYZE, BUFFERS)
SELECT p.id, p.author_id, u.name, p.title, p.body, p.likes_count, p.version, p.created_at, p.updated_at
FROM posts p JOIN users u ON u.id = p.author_id
WHERE p.author_id = (SELECT min(id) FROM users WHERE email LIKE 'seed.user%') + 42
ORDER BY p.created_at DESC, p.id DESC
LIMIT 20 OFFSET 0;

\echo '=== 2. Общая лента: первая страница'
EXPLAIN (ANALYZE, BUFFERS)
SELECT p.id, p.author_id, u.name, p.title, p.body, p.likes_count, p.version, p.created_at, p.updated_at
FROM posts p JOIN users u ON u.id = p.author_id
ORDER BY p.created_at DESC, p.id DESC
LIMIT 20 OFFSET 0;

\echo '=== 3. Общая лента: глубокая страница (OFFSET читает и выбрасывает 100000 строк)'
EXPLAIN (ANALYZE, BUFFERS)
SELECT p.id, p.author_id, u.name, p.title, p.body, p.likes_count, p.version, p.created_at, p.updated_at
FROM posts p JOIN users u ON u.id = p.author_id
ORDER BY p.created_at DESC, p.id DESC
LIMIT 20 OFFSET 100000;

\echo '=== 4. То же через курсор (keyset): база сразу встаёт на нужное место индекса'
-- Курсор — (created_at, id) последней записи предыдущей страницы; в приложении его
-- присылает клиент. Здесь он берётся заранее (\gset), чтобы измерить только сам запрос.
SELECT created_at AS cur_ts, id AS cur_id
FROM posts ORDER BY created_at DESC, id DESC OFFSET 100000 LIMIT 1 \gset

EXPLAIN (ANALYZE, BUFFERS)
SELECT p.id, p.author_id, u.name, p.title, p.body, p.likes_count, p.version, p.created_at, p.updated_at
FROM posts p JOIN users u ON u.id = p.author_id
WHERE (p.created_at, p.id) < (:'cur_ts', :cur_id)
ORDER BY p.created_at DESC, p.id DESC
LIMIT 20;

\echo '=== 5. Поиск лайков пользователя (так работает каскадное удаление пользователя)'
EXPLAIN (ANALYZE, BUFFERS)
SELECT post_id FROM post_likes
WHERE user_id = (SELECT min(id) FROM users WHERE email LIKE 'seed.user%') + 42;

-- ---------------------------------------------------------------------------
-- Поиск медленных запросов в работающем приложении
-- ---------------------------------------------------------------------------
-- (а) Журнал медленных запросов. В docker-compose.yml у postgres включено
--     log_min_duration_statement=200: в `docker compose logs db` попадёт всё, что
--     длится дольше 200 мс. Включить на лету:
--       ALTER SYSTEM SET log_min_duration_statement = 200;  SELECT pg_reload_conf();
--
-- (б) pg_stat_statements — статистика по каждому ТИПУ запроса (значения подставляются
--     как $1, $2, поэтому одинаковые запросы с разными параметрами складываются).
--     Нужны shared_preload_libraries=pg_stat_statements (в compose уже включено) и:
CREATE EXTENSION IF NOT EXISTS pg_stat_statements;
SELECT pg_stat_statements_reset();

-- Дальше поработайте с приложением, затем смотрите:
--   самые долгие в сумме (кандидаты на индекс или переписывание):
--     SELECT calls, round(total_exec_time::numeric, 1) AS total_ms,
--            round(mean_exec_time::numeric, 2) AS mean_ms, left(query, 80) AS query
--       FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 10;
--   признак N+1: один и тот же простой запрос с огромным calls
--     SELECT calls, left(query, 80) FROM pg_stat_statements ORDER BY calls DESC LIMIT 10;
