#!/usr/bin/env bash
# Демонстрация конкурентных изменений (ЛР 7) на настоящей PostgreSQL.
#
# Запуск:   DATABASE_URL=postgres://app:app@localhost:5432/app ./scripts/concurrency_demo.sh
# Нужен только клиент psql. Для базы из docker-compose.yml откройте порт: раскомментируйте
# "5432:5432" у сервиса db и перезапустите `docker compose up -d`.
#
# Скрипт создаёт временных пользователей и пост, запускает десятки параллельных
# сессий psql, проверяет результат и удаляет за собой всё созданное.
# SQL ниже повторяет запросы из internal/repository/postgres_posts.go.
set -euo pipefail

: "${DATABASE_URL:?set DATABASE_URL}"
PSQL=(psql "$DATABASE_URL" -X -q -v ON_ERROR_STOP=1 -At)
TAG="conc$$"
N=50
fail=0

q() { "${PSQL[@]}" -c "$1"; }

cleanup() { q "DELETE FROM users WHERE email LIKE '$TAG.%@demo.local'" >/dev/null 2>&1 || true; }
trap cleanup EXIT

# ---- подготовка -----------------------------------------------------------------
q "INSERT INTO users (name, email, password_hash)
   SELECT 'Demo ' || g, '$TAG.' || g || '@demo.local', '' FROM generate_series(0, $N) g" >/dev/null
AUTHOR=$(q "SELECT id FROM users WHERE email = '$TAG.0@demo.local'")
mapfile -t USERS < <(q "SELECT id FROM users WHERE email LIKE '$TAG.%@demo.local' AND id <> $AUTHOR ORDER BY id")

new_post() { q "INSERT INTO posts (author_id, title, body) VALUES ($AUTHOR, 'demo', 'demo') RETURNING id"; }

# Все сессии стартуют одновременно: каждая ждёт общий момент старта.
barrier() { echo "SELECT pg_sleep(GREATEST(0, $START - extract(epoch FROM clock_timestamp())));"; }
run_parallel() { # run_parallel <число сессий> <генератор SQL: получает номер сессии>
  START=$(date -d '+1 second' +%s.%N)
  local pids=() i
  for ((i = 0; i < $1; i++)); do
    { barrier; "$2" "$i"; } | "${PSQL[@]}" -f - >> "$OUT" 2>&1 &
    pids+=($!)
  done
  wait "${pids[@]}"
}

check() { # check <описание> <ожидалось> <получилось>
  if [[ "$2" == "$3" ]]; then echo "  OK    $1: $3"; else echo "  FAIL  $1: ожидалось $2, получили $3"; fail=1; fi
}

# ---- A. лайки от 50 разных пользователей -----------------------------------------
echo "A. $N пользователей одновременно лайкают один пост (транзакция + «likes_count + 1»)"
POST=$(new_post)
like_sql() {
  cat <<SQL
DO \$\$ DECLARE n int; BEGIN
  INSERT INTO post_likes (post_id, user_id) VALUES ($POST, ${USERS[$1]}) ON CONFLICT DO NOTHING;
  GET DIAGNOSTICS n = ROW_COUNT;
  IF n = 1 THEN
    PERFORM pg_sleep(0.02);   -- расширяем окно гонки между двумя записями
    UPDATE posts SET likes_count = likes_count + 1 WHERE id = $POST;
  END IF;
END \$\$;
SQL
}
OUT=$(mktemp); run_parallel "$N" like_sql
check "счётчик" "$N" "$(q "SELECT likes_count FROM posts WHERE id = $POST")"
check "строк в post_likes" "$N" "$(q "SELECT count(*) FROM post_likes WHERE post_id = $POST")"

# ---- B. один пользователь лайкает 30 раз одновременно ----------------------------
echo "B. Один пользователь жмёт «лайк» 30 раз одновременно (идемпотентность)"
POST=$(new_post)
same_user_sql() {
  cat <<SQL
DO \$\$ DECLARE n int; BEGIN
  INSERT INTO post_likes (post_id, user_id) VALUES ($POST, ${USERS[0]}) ON CONFLICT DO NOTHING;
  GET DIAGNOSTICS n = ROW_COUNT;
  IF n = 1 THEN PERFORM pg_sleep(0.02); UPDATE posts SET likes_count = likes_count + 1 WHERE id = $POST; END IF;
END \$\$;
SQL
}
OUT=$(mktemp); run_parallel 30 same_user_sql
check "счётчик" 1 "$(q "SELECT likes_count FROM posts WHERE id = $POST")"
check "строк в post_likes" 1 "$(q "SELECT count(*) FROM post_likes WHERE post_id = $POST")"

# ---- C. оптимистичная блокировка --------------------------------------------------
echo "C. 20 авторов одновременно редактируют пост, прочитав версию 1 (оптимистичная блокировка)"
POST=$(new_post)
update_sql() {
  cat <<SQL
DO \$\$ DECLARE n int; BEGIN
  UPDATE posts SET title = 'edit $1', version = version + 1, updated_at = now()
   WHERE id = $POST AND author_id = $AUTHOR AND version = 1;
  GET DIAGNOSTICS n = ROW_COUNT;
  RAISE NOTICE 'RESULT %', CASE WHEN n = 1 THEN 'updated' ELSE 'conflict' END;
END \$\$;
SQL
}
OUT=$(mktemp); run_parallel 20 update_sql
check "успешных обновлений" 1 "$(grep -c 'RESULT updated' "$OUT" || true)"
check "отказов (409)" 19 "$(grep -c 'RESULT conflict' "$OUT" || true)"
check "версия поста" 2 "$(q "SELECT version FROM posts WHERE id = $POST")"

# ---- D. для сравнения: как НЕ надо ------------------------------------------------
echo "D. Для сравнения: «прочитал в приложении, прибавил, записал» (потерянные обновления)"
POST=$(new_post)
naive_sql() {
  cat <<SQL
DO \$\$ DECLARE c int; BEGIN
  SELECT likes_count INTO c FROM posts WHERE id = $POST;    -- прочитали
  PERFORM pg_sleep(0.05);                                   -- «приложение думает»
  UPDATE posts SET likes_count = c + 1 WHERE id = $POST;    -- записали старое значение + 1
END \$\$;
SQL
}
OUT=$(mktemp); run_parallel "$N" naive_sql
GOT=$(q "SELECT likes_count FROM posts WHERE id = $POST")
echo "  было $N одновременных лайков, в счётчике: $GOT (потеряно: $((N - GOT)))"
[[ "$GOT" -lt "$N" ]] || { echo "  (необычно: потерь нет, повторите запуск)"; }

echo
if [[ $fail -eq 0 ]]; then echo "Все проверки пройдены."; else echo "ЕСТЬ ОШИБКИ."; exit 1; fi
