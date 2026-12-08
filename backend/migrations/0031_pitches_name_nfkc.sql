-- 0031_pitches_name_nfkc.sql
-- pitches: ключ поиска и дублей — по NFKC-копии названия (решение пользователя 08.12; план pitches, правка перед
-- Task 6). С П10 название хранится в NFC «как ввели», а normalize_text сама NFKC не делает: «㎡», надстрочные цифры и
-- буквы и цифры в кружках выпадали из ключа («Зал 100㎡» не находился по «100м2», «Поле²» ≠ «Поле2»). Хранение и
-- отображение не меняются; NFKC — только в выражении ключа (и в форме поиска q — запрос модуля NormalizeQuery).
-- normalize(text, NFKC) — IMMUTABLE (PG 18), годится в генерируемую колонку. SET EXPRESSION переписывает таблицу и её
-- индексы (pitches_city_published_idx — по name_normalized) без триггеров (соглашение backend-schema.md); уникальных
-- индексов на name_normalized нет — столкновений быть не может. normalize_text не меняется — другие *_normalized не
-- затронуты.

-- +goose Up
ALTER TABLE pitches ALTER COLUMN name_normalized SET EXPRESSION AS (normalize_text(normalize(name, NFKC)));

-- +goose Down
ALTER TABLE pitches ALTER COLUMN name_normalized SET EXPRESSION AS (normalize_text(name));
