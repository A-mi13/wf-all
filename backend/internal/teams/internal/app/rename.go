package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Rename — переименование (спека §3.3, Р18, Р19, Р57). До транзакции: город команды и geo.City (slug города и название
// на языке страны; не виден — ErrNotFound). В одной db.InTx: замок команды → только капитан (иначе ErrForbiddenRole) →
// active или пауза captain_away (editable) → версия → CleanName → classifyName: то же название — без записи (и при
// исчерпанной квоте); исправление написания — name, display_name, version + 1, teams.renamed без квоты (slug и
// renamed_at прежние; решение пользователя 15.12); иначе 90 дней с прошлого переименования (ErrRenameTooSoon с available_at) → новый slug строкой
// истории (прежние остаются навсегда; свой прежний — снова он) → name, display_name, slug, renamed_at, version + 1 →
// teams.renamed. Занято в городе — 23505 → ErrNameTaken.
func (a *App) Rename(ctx context.Context, actorID, teamID uuid.UUID, name string, version int64,
	locale string,
) (Team, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: город команды: %w", err)
	}
	_, city, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return Team{}, err
	}
	now := a.d.Clock.Now()
	var row teamsdb.ReadTeamsRow
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) {
			return ErrForbiddenRole
		}
		if !editable(st) {
			return ErrTeamNotActive
		}
		if st.Version != version {
			return ErrVersionConflict
		}
		clean, fe := domain.CleanName(name)
		if fe != nil {
			return fe
		}
		kind, err := classifyName(ctx, q, teamID, st.Name, clean)
		if err != nil {
			return err
		}
		if kind == nameSame {
			row, err = readTeam(ctx, q, teamID, actorID)
			return err
		}
		if kind == nameNew && st.RenamedAt != nil {
			if at := st.RenamedAt.Add(domain.RenameEvery); at.After(now) {
				return &TooSoonError{Err: ErrRenameTooSoon, At: at}
			}
		}
		v, err := writeName(ctx, q, teamID, kind, city, clean, now)
		if err != nil {
			return err
		}
		if _, err := events.Publish(ctx, Renamed(TeamRef{ID: teamID, CityID: cityID, Version: v},
			SourceTeam)); err != nil {
			return err
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return Team{}, uniqueToCode(err)
	}
	return a.assemble(row, city, actorID), nil
}

// nameKind — что сделать с новым названием команды.
type nameKind int

const (
	nameSame    nameKind = iota // хранимая форма совпала точно — без записи
	nameRespell                 // тот же ключ уникальности, другое написание — исправление без квоты
	nameNew                     // новое название — переименование
)

// classifyName — сверка очищенного названия clean с текущим cur: точное совпадение хранимой формы (NFC после
// CleanNFC) — nameSame; тот же ключ уникальности (SameName: NFKC + normalize_text — регистр, ё/е, диакритика,
// пунктуация) и тот же непустой скелет (domain.Respelling: буквы и цифры любой письменности) — nameRespell; иначе
// nameNew.
func classifyName(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, cur, clean string) (nameKind, error) {
	if clean == cur {
		return nameSame, nil
	}
	same, err := q.SameName(ctx, teamsdb.SameNameParams{Name: clean, ID: teamID})
	if err != nil {
		return 0, fmt.Errorf("teams: сверка названия: %w", err)
	}
	if same && domain.Respelling(cur, clean) {
		return nameRespell, nil
	}
	return nameNew, nil
}

// writeName — запись названия под замком команды (общая у Rename и ForceRename): исправление написания — RespellTeam
// (slug и renamed_at прежние: ключ тот же, свой — name_taken невозможен; транслит нового написания может отличаться,
// но адрес команды не меняется); переименование — claimSlug (строка истории раньше teams.slug) и RenameTeam
// (renamed_at = now). Возвращает новую версию.
func writeName(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, kind nameKind, city TeamCity, clean string,
	now time.Time,
) (int64, error) {
	display := domain.DisplayName(clean, city.Name)
	if kind == nameRespell {
		v, err := q.RespellTeam(ctx, teamsdb.RespellTeamParams{Name: clean, DisplayName: display, Now: now, ID: teamID})
		if err != nil {
			return 0, fmt.Errorf("teams: исправление написания: %w", err)
		}
		return v, nil
	}
	slug, err := claimSlug(ctx, q, teamID, city.Slug, clean, now)
	if err != nil {
		return 0, err
	}
	v, err := q.RenameTeam(ctx, teamsdb.RenameTeamParams{Name: clean, DisplayName: display, Slug: slug, Now: now,
		ID: teamID})
	if err != nil {
		return 0, fmt.Errorf("teams: переименование: %w", err)
	}
	return v, nil
}
