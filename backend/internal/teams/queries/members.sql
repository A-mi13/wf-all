-- Состав (спека teams §3.7, §3.8; план teams 1, Task 6, R9, R21, Р48): строки состава по роли смотрящего, правка
-- позиции и номера, удаление и выход. Пишет только api в транзакции ручки под замком команды (LockTeam — teams.sql);
-- строки членства — следующими операторами (порядок замков §3.16: teams → team_members). is_public — только из
-- players_read_profiles (своей копии условий нет); человек в периоде удаления — нигде (identity_read_users.hidden).

-- name: RosterMembers :many
-- активные не скрытые члены, кроме капитана, по нику: публичность (П2), позиция, номер, дата вступления
SELECT m.user_id,
       u.nickname::text AS nickname,
       coalesce(p.is_public, false)::boolean AS is_public,
       coalesce(m.position::text, '')::text AS position,
       m.shirt_number,
       m.joined_at
  FROM team_members m
  JOIN identity_read_users u ON u.id = m.user_id
  LEFT JOIN players_read_profiles p ON p.user_id = m.user_id
 WHERE m.team_id = @team_id AND m.status = 'active' AND NOT u.hidden AND m.user_id <> @captain_id
 ORDER BY u.nickname, m.user_id;

-- name: ActiveMember :one
-- активное членство игрока: скрыт ли он (период удаления); нет строки — не активный член
SELECT u.hidden
  FROM team_members m
  JOIN identity_read_users u ON u.id = m.user_id
 WHERE m.team_id = @team_id AND m.user_id = @user_id AND m.status = 'active';

-- name: UpdateMemberFields :one
-- позиция и номер (R4: без версии, последняя запись выигрывает); номер занят — 23505 team_members_shirt_key
UPDATE team_members
   SET position     = sqlc.narg(position)::text::player_position,
       shirt_number = sqlc.narg(shirt_number)::smallint,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'active'
RETURNING joined_at;

-- name: RemoveMembership :exec
-- удаление капитаном или вице (Р5): строка остаётся, код причины — только в событии (CHECK: leave_reason = removed)
UPDATE team_members
   SET status       = 'removed',
       removed_by   = @removed_by::uuid,
       leave_reason = 'removed',
       left_at      = sqlc.arg(now)::timestamptz,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'active';

-- name: LeaveMembership :exec
-- выход сам (§3.7): left, self; строка остаётся
UPDATE team_members
   SET status       = 'left',
       leave_reason = 'self',
       left_at      = sqlc.arg(now)::timestamptz,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'active';
