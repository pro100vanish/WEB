-- Индексы под реальные запросы (ЛР 7). Без них оба основных запроса читают
-- всю таблицу posts (Seq Scan) и сортируют результат.
--
-- 1. Лента автора:  WHERE author_id = $1 ORDER BY created_at DESC, id DESC
-- 2. Общая лента:   ORDER BY created_at DESC, id DESC
-- Порядок и направление столбцов в индексе совпадают с ORDER BY, поэтому
-- отдельная сортировка не нужна: достаточно прочитать первые LIMIT записей индекса.
CREATE INDEX idx_posts_author_created ON posts (author_id, created_at DESC, id DESC);
CREATE INDEX idx_posts_created        ON posts (created_at DESC, id DESC);

-- Первичный ключ post_likes начинается с post_id и ускоряет только поиск по посту.
-- Каскадное удаление пользователя ищет его лайки по user_id: без этого индекса
-- каждое такое удаление читало бы всю таблицу лайков.
CREATE INDEX idx_post_likes_user ON post_likes (user_id);
