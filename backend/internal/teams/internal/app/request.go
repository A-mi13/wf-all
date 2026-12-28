package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// declineReasons — TeamDeclineReason (R13); поле тела отказа — reason_code.
var declineReasons = []string{"roster_full", "not_a_fit", "other"}

// JoinByInvite — вступление по коду ссылки (спека §3.4, Р55). До транзакции: код канонической формы, строка по hash,
// команда видна (иначе — тот же ErrInviteInvalid). Одна db.InTx: замок команды → ссылка перечитана живой и той же
// команды, команда не распущена (иначе ErrInviteInvalid) → просроченное открытое пары — expired (R3) → уже активный
// член — 200 с членством → открытое приглашение этой команды — принимается (Р55) → direct — joinLocked с лимитом (путь
// link) → request: joinLocked без лимита → своя открытая заявка — 200 с ней → отказ меньше 7 дней назад —
// ErrRequestCooldown → заявка (source link, 30 дней), teams.join_requested. Своя открытая заявка при вступлении (уже
// член, direct) закрывается accepted с teams.join_decided (ревью I1).
func (a *App) JoinByInvite(ctx context.Context, userID uuid.UUID, code string, message *string) (JoinOutcome, error) {
	hash, ok := domain.InviteCodeHash(code)
	if !ok {
		return JoinOutcome{}, ErrInviteInvalid
	}
	ref, err := teamsdb.New(a.d.DB).LinkByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return JoinOutcome{}, ErrInviteInvalid
	}
	if err != nil {
		return JoinOutcome{}, fmt.Errorf("teams: ссылка: %w", err)
	}
	teamID := ref.TeamID
	city, err := a.teamCity(ctx, teamID)
	if errors.Is(err, ErrNotFound) {
		return JoinOutcome{}, ErrInviteInvalid
	}
	if err != nil {
		return JoinOutcome{}, err
	}
	now := a.d.Clock.Now()
	var out JoinOutcome
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		// ссылка распущенной команды погашена (роспуск её отзывает); пауза — дальше, team_not_active
		link, err := q.LinkByHash(ctx, hash)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (link.TeamID != teamID || st.Status == domain.StatusArchived ||
			!linkLive(link.RevokedAt, link.ExpiresAt, now)) {
			return ErrInviteInvalid
		}
		if err != nil {
			return fmt.Errorf("teams: ссылка: %w", err)
		}
		open, ok, err := openOfPair(ctx, q, teamID, userID, now)
		if err != nil {
			return err
		}
		// своя открытая заявка при вступлении (уже член или direct) закрывается accepted: иначе капитан позже «принял»
		// бы её и вернул игрока, который сам ушёл (ревью I1)
		ownRequest := ok && open.Kind == kindRequest
		member, err := isActiveMember(ctx, q, teamID, userID)
		if err != nil {
			return err
		}
		if member {
			if ownRequest {
				if err := decide(ctx, q, teamID, st, open.ID, userID, userID, kindRequest, DecisionAccepted, nil,
					now); err != nil {
					return err
				}
			}
			m, err := membershipOf(ctx, q, st, teamID, userID)
			out = memberOut(m)
			return err
		}
		if ok && open.Kind == kindInvite {
			m, err := a.acceptOpen(ctx, tx, q, teamID, st, open.ID, userID, userID, kindInvite, false, now)
			out = memberOut(m)
			return err
		}
		if link.Mode == ModeDirect {
			m, err := a.joinLocked(ctx, tx, q, teamID, st, userID, now, joinMode{accept: true, path: PathLink})
			if err == nil && ownRequest {
				err = decide(ctx, q, teamID, st, open.ID, userID, userID, kindRequest, DecisionAccepted, nil, now)
			}
			out = memberOut(m)
			return err
		}
		out, err = a.newRequest(ctx, tx, q, teamID, st, userID, city, SourceLink, message, open, ok, now)
		return err
	})
	if err != nil {
		return JoinOutcome{}, err
	}
	return out, nil
}

// RequestToJoin — заявка с карточки (спека §3.6, Р4, Р23, Р55). До транзакции: сообщение (CleanMessage: длина 200,
// одна строка — иначе 422 body.message), команда видна. Одна db.InTx: замок команды → не archived → просроченное
// открытое пары — expired (R3) → открытое приглашение — принимается и на паузе (Р55, CanDecideOpen, F2 плана 2; 200
// member) → active (CanCreateRequest, R10; иначе ErrTeamNotActive) → joinLocked без лимита (уже член —
// ErrAlreadyMember, причины — IneligibleError) → своя открытая заявка — 200 с ней → отказ меньше 7 дней назад —
// ErrRequestCooldown → заявка (source request, 30 дней), teams.join_requested.
func (a *App) RequestToJoin(ctx context.Context, userID, teamID uuid.UUID, message *string) (JoinOutcome, error) {
	if _, err := cleanMessage(message); err != nil {
		return JoinOutcome{}, err
	}
	city, err := a.teamCity(ctx, teamID)
	if err != nil {
		return JoinOutcome{}, err
	}
	now := a.d.Clock.Now()
	var out JoinOutcome
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		// архивная — ни встречного, ни новой (её обращения закрыты роспуском)
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		open, ok, err := openOfPair(ctx, q, teamID, userID, now)
		if err != nil {
			return err
		}
		// встречное приглашение решается и на паузе (CanDecideOpen в acceptOpen; F2 плана 2)
		if ok && open.Kind == kindInvite {
			m, err := a.acceptOpen(ctx, tx, q, teamID, st, open.ID, userID, userID, kindInvite, false, now)
			out = memberOut(m)
			return err
		}
		if !domain.CanCreateRequest(st.Status) {
			return ErrTeamNotActive
		}
		out, err = a.newRequest(ctx, tx, q, teamID, st, userID, city, SourceRequest, message, open, ok, now)
		return err
	})
	if err != nil {
		return JoinOutcome{}, err
	}
	return out, nil
}

// newRequest — ветка «заявка» ссылки request и заявки с карточки под замком команды: joinLocked без лимита → своя
// открытая заявка (open, ok) — 200 с ней → кулдаун → сообщение → запись и teams.join_requested (201).
func (a *App) newRequest(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID uuid.UUID, st teamsdb.TeamStateRow,
	userID uuid.UUID, city TeamCity, source string, message *string, open teamsdb.OpenOfPairRow, ok bool, now time.Time,
) (JoinOutcome, error) {
	if _, err := a.joinLocked(ctx, tx, q, teamID, st, userID, now, joinMode{path: source}); err != nil {
		return JoinOutcome{}, err
	}
	if ok {
		return a.requestOut(ctx, q, open.ID, teamID, userID, city, false, false)
	}
	if err := cooldown(ctx, q, teamID, userID, kindRequest, ErrRequestCooldown, now); err != nil {
		return JoinOutcome{}, err
	}
	msg, err := cleanMessage(message)
	if err != nil {
		return JoinOutcome{}, err
	}
	reqID := id.New()
	if err := q.InsertRequest(ctx, teamsdb.InsertRequestParams{ID: reqID, TeamID: teamID, UserID: userID,
		Kind: kindRequest, Message: msg, Source: &source, Now: now, ExpiresAt: now.Add(domain.RequestTTL)}); err != nil {
		return JoinOutcome{}, fmt.Errorf("teams: заявка: %w", err)
	}
	if _, err := events.Publish(ctx, JoinRequested(TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}, reqID,
		userID, source)); err != nil {
		return JoinOutcome{}, err
	}
	return a.requestOut(ctx, q, reqID, teamID, userID, city, false, true)
}

// cleanMessage — сообщение заявки в форме хранения (поправка 4): nil или пусто после очистки — NULL.
func cleanMessage(message *string) (*string, error) {
	if message == nil {
		return nil, nil
	}
	m, fe := domain.CleanMessage(*message)
	if fe != nil {
		return nil, fe
	}
	if m == "" {
		return nil, nil
	}
	return &m, nil
}

// AcceptRequest — капитан или вице принимает заявку (спека §3.6, §8, Б-04). До транзакции: заявка есть (иначе
// ErrNotFound), команда видна. Одна db.InTx: замок команды → роль → замок заявки → заявитель в бане или периоде
// удаления — ErrNotFound (поправка 2) → уже accepted — текущее членство (повтор: раньше лимита) → закрыта или просрочена
// — ErrRequestClosed → joinLocked заново (возраст на сегодня, лимит; account_restricted капитану не уходит) → accepted,
// teams.join_decided {accepted}.
func (a *App) AcceptRequest(ctx context.Context, actorID, requestID uuid.UUID) (Membership, error) {
	ref, err := a.requestRef(ctx, requestID, kindRequest)
	if err != nil {
		return Membership{}, err
	}
	if err := a.visibleTeam(ctx, ref.TeamID); err != nil {
		return Membership{}, err
	}
	now := a.d.Clock.Now()
	var out Membership
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, r, err := a.lockLeadRequest(ctx, q, ref.TeamID, requestID, actorID)
		if err != nil {
			return err
		}
		if r.Status == RequestAccepted {
			out, err = membershipOf(ctx, q, st, ref.TeamID, r.UserID)
			return err
		}
		if !isOpen(r, now) {
			return ErrRequestClosed
		}
		out, err = a.acceptOpen(ctx, tx, q, ref.TeamID, st, requestID, r.UserID, actorID, kindRequest, true, now)
		return err
	})
	if err != nil {
		return Membership{}, err
	}
	return out, nil
}

// lockLeadRequest — замок команды → капитан или вице (ErrForbiddenRole) → замок заявки → заявитель в бане или периоде
// удаления — ErrNotFound (его заявки капитану и вице не видны, поправка 2).
func (a *App) lockLeadRequest(ctx context.Context, q *teamsdb.Queries, teamID, requestID, actorID uuid.UUID) (
	teamsdb.TeamStateRow, teamsdb.LockRequestRow, error,
) {
	st, err := lockState(ctx, q, teamID)
	if err != nil {
		return st, teamsdb.LockRequestRow{}, err
	}
	if !isCaptain(st, actorID) && !isVice(st, actorID) {
		return st, teamsdb.LockRequestRow{}, ErrForbiddenRole
	}
	r, err := lockRequest(ctx, q, requestID, teamID)
	if err != nil {
		return st, r, err
	}
	hidden, err := restricted(ctx, q, r.UserID)
	if err != nil {
		return st, r, err
	}
	if hidden {
		return st, r, ErrNotFound
	}
	return st, r, nil
}

// DeclineRequest — капитан или вице отклоняет заявку с кодом TeamDeclineReason (иначе 422 body.reason_code enum):
// замок команды → роль → замок заявки → заявитель скрыт — ErrNotFound → закрыта — ErrRequestClosed → declined с кодом,
// teams.join_decided {declined, reason}. Повторно подать — через 7 дней.
func (a *App) DeclineRequest(ctx context.Context, actorID, requestID uuid.UUID, reasonCode string) (JoinRequest, error) {
	if !slices.Contains(declineReasons, reasonCode) {
		return JoinRequest{}, &domain.FieldError{Field: fieldReasonCode, Rule: domain.RuleEnum}
	}
	ref, err := a.requestRef(ctx, requestID, kindRequest)
	if err != nil {
		return JoinRequest{}, err
	}
	city, err := a.teamCity(ctx, ref.TeamID)
	if err != nil {
		return JoinRequest{}, err
	}
	now := a.d.Clock.Now()
	var out JoinRequest
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, r, err := a.lockLeadRequest(ctx, q, ref.TeamID, requestID, actorID)
		if err != nil {
			return err
		}
		if !isOpen(r, now) {
			return ErrRequestClosed
		}
		if err := decide(ctx, q, ref.TeamID, st, requestID, r.UserID, actorID, kindRequest, DecisionDeclined,
			&reasonCode, now); err != nil {
			return err
		}
		o, err := a.requestOut(ctx, q, requestID, ref.TeamID, actorID, city, true, false)
		if err != nil {
			return err
		}
		out = *o.Request
		return nil
	})
	if err != nil {
		return JoinRequest{}, err
	}
	return out, nil
}

// WithdrawRequest — игрок отзывает свою заявку (§3.6): чужая или нет — ErrNotFound; замок команды → замок заявки →
// закрыта — ErrRequestClosed → withdrawn, teams.join_decided {withdrawn}.
func (a *App) WithdrawRequest(ctx context.Context, userID, requestID uuid.UUID) (JoinRequest, error) {
	ref, err := a.requestRef(ctx, requestID, kindRequest)
	if err == nil && ref.UserID != userID {
		err = ErrNotFound
	}
	if err != nil {
		return JoinRequest{}, err
	}
	city, err := a.teamCity(ctx, ref.TeamID)
	if err != nil {
		return JoinRequest{}, err
	}
	now := a.d.Clock.Now()
	var out JoinRequest
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, ref.TeamID)
		if err != nil {
			return err
		}
		r, err := lockRequest(ctx, q, requestID, ref.TeamID)
		if err != nil {
			return err
		}
		if !isOpen(r, now) {
			return ErrRequestClosed
		}
		if err := decide(ctx, q, ref.TeamID, st, requestID, userID, userID, kindRequest, DecisionWithdrawn, nil,
			now); err != nil {
			return err
		}
		o, err := a.requestOut(ctx, q, requestID, ref.TeamID, userID, city, false, false)
		if err != nil {
			return err
		}
		out = *o.Request
		return nil
	})
	if err != nil {
		return JoinRequest{}, err
	}
	return out, nil
}

// TeamRequests — заявки команды капитану и вице (§3.6, Р27, R3): заявитель в бане или периоде удаления не виден;
// fits_age — у каждой заявки (source request и link), без возраста; просроченная открытая — expired.
func (a *App) TeamRequests(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string,
	limit int,
) (RequestPage, error) {
	rows, team, t, next, err := a.teamPage(ctx, actorID, teamID, kindRequest, status, cursor, limit)
	if err != nil {
		return RequestPage{}, err
	}
	out := RequestPage{Items: make([]JoinRequest, 0, len(rows)), NextCursor: next}
	for _, r := range rows {
		out.Items = append(out.Items, joinRequestOf(r, team, true, t))
	}
	return out, nil
}

// MyRequests — заявки игрока (§3.6, R3), новые первыми; без адресата и fits_age.
func (a *App) MyRequests(ctx context.Context, userID uuid.UUID, status, cursor string, limit int) (RequestPage, error) {
	rows, teams, next, err := a.myPage(ctx, userID, kindRequest, status, cursor, limit)
	if err != nil {
		return RequestPage{}, err
	}
	out := RequestPage{Items: make([]JoinRequest, 0, len(rows)), NextCursor: next}
	for _, r := range rows {
		if t, ok := teams[r.TeamID]; ok {
			out.Items = append(out.Items, joinRequestOf(r, t.summary, false, domain.Thresholds{}))
		}
	}
	return out, nil
}
