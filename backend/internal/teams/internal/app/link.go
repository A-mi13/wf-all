package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// fieldMode — поле режима ссылки (TeamInviteLinkCreate.mode).
const fieldMode = "mode"

var linkModes = []string{ModeRequest, ModeDirect}

// LinkAAD — привязка шифротекста кода к строке ссылки (R18): «teams.invite:<team_id>» — код чужой команды не откроется.
func LinkAAD(teamID uuid.UUID) []byte { return []byte("teams.invite:" + teamID.String()) }

// IssueLink — новая ссылка (спека §3.4, Р1, Р2, R18). До транзакции: режим из TeamInviteMode (иначе 422 body.mode
// enum), команда есть и её город виден, код (16 случайных байт) и его шифротекст текущим ключом кольца. Одна db.InTx:
// замок команды → капитан или вице (ErrForbiddenRole) → active (ErrTeamNotActive, R10) → строка ссылки перезаписана
// (новый hash гасит прежний код, отзыв снят). Код — только в ответе: не в базе открыто, не в событиях и журнале.
func (a *App) IssueLink(ctx context.Context, actorID, teamID uuid.UUID, mode string) (InviteLink, error) {
	if !slices.Contains(linkModes, mode) {
		return InviteLink{}, &domain.FieldError{Field: fieldMode, Rule: domain.RuleEnum}
	}
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return InviteLink{}, err
	}
	code, err := domain.NewInviteCode(rand.Reader)
	if err != nil {
		return InviteLink{}, err
	}
	hash, _ := domain.InviteCodeHash(code)
	enc, keyID, err := a.d.InviteKeys.Seal([]byte(code), LinkAAD(teamID))
	if err != nil {
		return InviteLink{}, fmt.Errorf("teams: шифрование кода ссылки: %w", err)
	}
	now := a.d.Clock.Now()
	var slug string
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if !domain.CanCreateRequest(st.Status) {
			return ErrTeamNotActive
		}
		if slug, err = q.TeamSlug(ctx, teamID); err != nil {
			return fmt.Errorf("teams: slug: %w", err)
		}
		if err := q.UpsertLink(ctx, teamsdb.UpsertLinkParams{TeamID: teamID, CodeHash: hash, CodeEnc: enc, KeyID: keyID,
			Mode: mode, CreatedBy: actorID, Now: now, ExpiresAt: now.Add(domain.LinkTTL)}); err != nil {
			return fmt.Errorf("teams: ссылка: %w", err)
		}
		return nil
	})
	if err != nil {
		return InviteLink{}, err
	}
	return a.inviteLink(code, slug, mode, now, now.Add(domain.LinkTTL)), nil
}

// Link — живая ссылка с кодом капитану и вице (П8, R18). Без транзакции до перешифровки: команда есть и город виден,
// роль, строка ссылки живая (не отозвана, не истекла; иначе ErrInviteInvalid) и открывается кольцом (ключ ушёл или
// шифротекст битый — ErrInviteInvalid и запись журнала с team_id и key_id). Ключ строки не текущий — перешифровка в
// своей db.InTx условным UPDATE (hash и ключ те же, что прочитаны); 0 строк — ссылку перевыпустили параллельно:
// перечитать и отдать текущую, новый код не затирается (ревью плана I7).
func (a *App) Link(ctx context.Context, actorID, teamID uuid.UUID) (InviteLink, error) {
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return InviteLink{}, err
	}
	q := teamsdb.New(a.d.DB)
	st, err := q.TeamState(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InviteLink{}, ErrNotFound
	}
	if err != nil {
		return InviteLink{}, fmt.Errorf("teams: команда: %w", err)
	}
	if !isCaptain(st, actorID) && !isVice(st, actorID) {
		return InviteLink{}, ErrForbiddenRole
	}
	slug, err := q.TeamSlug(ctx, teamID)
	if err != nil {
		return InviteLink{}, fmt.Errorf("teams: slug: %w", err)
	}
	link, row, err := a.openLink(ctx, q, teamID, slug)
	if err != nil || row.KeyID == a.d.InviteKeys.CurrentID() {
		return link, err
	}
	resealed, err := a.resealLink(ctx, teamID, []byte(link.Code), row.CodeHash, row.KeyID)
	if err != nil {
		return InviteLink{}, err
	}
	if !resealed {
		link, _, err = a.openLink(ctx, q, teamID, slug)
	}
	return link, err
}

// openLink — живая ссылка команды, расшифрованная кольцом; нет, отозвана, истекла, не открывается — ErrInviteInvalid.
func (a *App) openLink(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, slug string) (InviteLink,
	teamsdb.LinkByTeamRow, error,
) {
	row, err := q.LinkByTeam(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InviteLink{}, row, ErrInviteInvalid
	}
	if err != nil {
		return InviteLink{}, row, fmt.Errorf("teams: ссылка: %w", err)
	}
	if !linkLive(row.RevokedAt, row.ExpiresAt, a.d.Clock.Now()) {
		return InviteLink{}, row, ErrInviteInvalid
	}
	code, err := a.d.InviteKeys.Open(row.CodeEnc, row.KeyID, LinkAAD(teamID))
	if err != nil {
		// кода и hash в журнале нет — только строка и ключ (R18)
		a.d.Log.WarnContext(ctx, "teams: код ссылки не открывается кольцом", "team_id", teamID.String(),
			"key_id", row.KeyID, "error", err.Error())
		return InviteLink{}, row, ErrInviteInvalid
	}
	return a.inviteLink(string(code), slug, row.Mode, row.CreatedAt, row.ExpiresAt), row, nil
}

// resealLink — код под текущим ключом, если строка не изменилась с чтения (hash и ключ те же); false — перевыпустили.
func (a *App) resealLink(ctx context.Context, teamID uuid.UUID, code, oldHash []byte, oldKey string) (bool, error) {
	enc, keyID, err := a.d.InviteKeys.Seal(code, LinkAAD(teamID))
	if err != nil {
		return false, fmt.Errorf("teams: шифрование кода ссылки: %w", err)
	}
	var n int64
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		n, err = teamsdb.New(tx).ResealLink(ctx, teamsdb.ResealLinkParams{CodeEnc: enc, KeyID: keyID, TeamID: teamID,
			OldHash: oldHash, OldKey: oldKey})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("teams: перешифровка ссылки: %w", err)
	}
	return n == 1, nil
}

// RevokeLink — отзыв живой ссылки (§3.4): команда есть и город виден; замок команды → капитан или вице → revoked_at.
// Живой нет — без ошибки.
func (a *App) RevokeLink(ctx context.Context, actorID, teamID uuid.UUID) error {
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return err
	}
	return db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if err := q.RevokeLink(ctx, teamsdb.RevokeLinkParams{Now: a.d.Clock.Now(), TeamID: teamID}); err != nil {
			return fmt.Errorf("teams: отзыв ссылки: %w", err)
		}
		return nil
	})
}

// PreviewInvite — превью гостю (§3.4, Р28): код канонической формы → строка по hash → живая → команда active → город
// виден → название, город на языке страны, формат, число активных не скрытых, пороги, режим. Любой иной исход — один
// ErrInviteInvalid (нет, отозван, истёк, погашен, команда не active, страна выключена, неверная форма).
func (a *App) PreviewInvite(ctx context.Context, code, locale string) (InvitePreview, error) {
	hash, ok := domain.InviteCodeHash(code)
	if !ok {
		return InvitePreview{}, ErrInviteInvalid
	}
	q := teamsdb.New(a.d.DB)
	link, err := q.LinkByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvitePreview{}, ErrInviteInvalid
	}
	if err != nil {
		return InvitePreview{}, fmt.Errorf("teams: ссылка: %w", err)
	}
	if !linkLive(link.RevokedAt, link.ExpiresAt, a.d.Clock.Now()) {
		return InvitePreview{}, ErrInviteInvalid
	}
	tr, err := readTeam(ctx, q, link.TeamID, uuid.Nil)
	if err != nil {
		return InvitePreview{}, err
	}
	if tr.Status != domain.StatusActive {
		return InvitePreview{}, ErrInviteInvalid
	}
	_, city, err := a.cityView(ctx, tr.CityID, locale)
	if errors.Is(err, errCityHidden) {
		return InvitePreview{}, ErrInviteInvalid
	}
	if err != nil {
		return InvitePreview{}, err
	}
	return InvitePreview{Team: TeamPreview{Name: tr.Name, DisplayName: tr.DisplayName, CityName: city.Name,
		PrimaryFormat: domain.Format(tr.PrimaryFormat), ActiveCount: int(tr.ActiveCount), MinAge: intPtr(tr.MinAge),
		MaxAge: intPtr(tr.MaxAge)}, Mode: link.Mode, Valid: true}, nil
}

// linkLive — ссылка не отозвана и не истекла (ровно в момент истечения — истекла, R3).
func linkLive(revokedAt *time.Time, expiresAt, now time.Time) bool {
	return revokedAt == nil && expiresAt.After(now)
}

// inviteLink — ответ с кодом: адрес /t/<slug>#invite=<код> на origin веба (не настроен — nil). Код — во фрагменте
// адреса (решение пользователя 14.12): браузер не отправляет фрагмент на сервер веба — кода нет в журналах CDN и хостинга,
// в Referer и в кэше; его читает клиент.
func (a *App) inviteLink(code, slug, mode string, createdAt, expiresAt time.Time) InviteLink {
	l := InviteLink{Code: code, Mode: mode, CreatedAt: createdAt, ExpiresAt: expiresAt}
	if a.d.WebOrigin != "" {
		u := strings.TrimRight(a.d.WebOrigin, "/") + "/t/" + slug + "#invite=" + code
		l.URL = &u
	}
	return l
}
