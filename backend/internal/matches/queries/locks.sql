-- Замки matches. Замок и чтение под ним — двумя операторами: прочитанное до замка перечитывается.

-- name: LockMatch :one
-- строка матча до конца tx; нет матча — ErrNoRows
SELECT id FROM matches WHERE id = $1 FOR UPDATE;
