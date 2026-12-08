-- ЛР 8. Демонстрация SQL-инъекции и защиты от неё на настоящем PostgreSQL.
-- Запуск:  psql "$DATABASE_URL" -f db/sql_injection_demo.sql
-- Скрипт сам создаёт временную таблицу и ничего не оставляет после себя.

\set ON_ERROR_STOP on
BEGIN;
CREATE TEMP TABLE demo_users (id serial PRIMARY KEY, email text, secret text) ON COMMIT DROP;
INSERT INTO demo_users (email, secret) VALUES ('a@x.io', 'secret-A'), ('b@x.io', 'secret-B');

-- Ввод атакующего.
\set evil 'x'' OR ''1''=''1'

\echo '== 1. УЯЗВИМО: ввод вклеивается в текст запроса (так делает конкатенация строк) =='
SELECT 'SELECT email, secret FROM demo_users WHERE email = ''' || :'evil' || '''' AS naive_query \gset
\echo Запрос, который получила база:
\echo :naive_query
-- Выполняем именно собранный запрос: условие стало истинным для всех строк.
:naive_query;

\echo '== 2. БЕЗОПАСНО: параметр передаётся отдельно от текста запроса (как $1 в Go) =='
PREPARE find_user(text) AS SELECT email, secret FROM demo_users WHERE email = $1;
EXECUTE find_user(:'evil');
SELECT count(*) AS rows_returned_by_parameterized_query FROM (SELECT 1 FROM demo_users WHERE email = :'evil') t;

\echo '== 3. Подмена запроса через «;» не сработает: параметр — это просто строка =='
\set evil2 'x''; DROP TABLE demo_users; --'
EXECUTE find_user(:'evil2');
SELECT count(*) AS users_still_there FROM demo_users;
ROLLBACK;
