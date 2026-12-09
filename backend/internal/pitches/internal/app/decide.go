package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
)

// Решения модератора по полю и предложениям (спека §3.4 п. 5, §3.5, §3.8, §3.11, §7.2, Р29; план Task 9). Каждое —
// одна db.InTx (ручка под Idempotency-Key): FOR UPDATE поля первым отдельным оператором (§3.13) → строка под замком →
// право moderate в городе поля (не Allow — тот же 404, что несуществующее) → версия → переход → U5 → запись, события
// и аудит в той же транзакции. Ответ — карточка (или предложение) отдельным чтением после коммита.

// Сигнальные ошибки решений модератора; корень переводит их в коды контракта admin (R10).
var (
	ErrVersionConflict   = errors.New("pitches: версия поля в решении устарела")                  // 409
	ErrInvalidTransition = errors.New("pitches: решение не к этому статусу поля")                 // 409
	ErrSelfAction        = errors.New("pitches: решение о своём поле или предложении (связь U5)") // 409
)

// Действия журнала (audit_log.action) и типы объектов.
const (
	ActionPublished         = "pitches.published"
	ActionRejected          = "pitches.rejected"
	ActionUpdated           = "pitches.updated"
	ActionClosed            = "pitches.closed"
	ActionProposalAccepted  = "pitches.proposal_accepted"
	ActionProposalRejected  = "pitches.proposal_rejected"
	ActionPhotoTakenDown    = "pitches.photo_taken_down"
	ActionPhotosReviewed    = "pitches.photos_reviewed"
	ActionReportsDismissed  = "pitches.photo_reports_dismissed"
	objectPitch             = "pitch"
	objectProposal          = "pitch_edit_proposal"
	objectPhoto             = "pitch_photo"
	auditKeyReasonCode      = "reason_code" // «reason_code» — справочный код (audit.Mask не маскирует)
	auditKeyStatus          = "status"
	auditKeyVersion         = "version"
	auditKeyFields          = "fields"
	auditKeyObjectID        = "object_id"
	auditKeyPitchID         = "pitch_id"
	auditKeyPitchVersion    = "pitch_version"
	auditKeyPhotosReviewed  = "photos_reviewed"
	auditKeyPhotosDetached  = "photos_detached"
	auditKeyProposalsClosed = "proposals_closed"
)

// Actor — сотрудник решения: подпись — Staff.Label, версия учётки снимка сессии — Staff.Version (R38); Locale — язык
// названия города в ответе AdminPitch ("" — язык страны).
type Actor struct {
	Staff  *auth.Staff
	Locale string
}

// Decision — решение по полю: версия из карточки; код причины и комментарий ("" — нет) — у reject и close.
type Decision struct {
	Version             int64
	ReasonCode, Comment string
}

// Reason — код причины и комментарий решения по предложению ("" — нет).
type Reason struct{ ReasonCode, Comment string }

// lockedPitch — FOR UPDATE поля отдельным оператором (§3.13 п. 1), строка под замком и право perm модератора в её
// городе: нет поля или чужой город — notFound (одна и та же работа с базой).
func lockedPitch(ctx context.Context, tx pgx.Tx, st *auth.Staff, perm string, pitchID uuid.UUID,
	notFound error,
) (pitchesdb.ReadPitchRow, error) {
	if _, err := pitchesdb.New(tx).LockPitch(ctx, pitchID); errors.Is(err, pgx.ErrNoRows) {
		return pitchesdb.ReadPitchRow{}, notFound
	} else if err != nil {
		return pitchesdb.ReadPitchRow{}, fmt.Errorf("pitches: замок поля: %w", err)
	}
	row, err := readRow(ctx, tx, pitchID, uuid.Nil)
	if err != nil {
		return row, err
	}
	if st.Decide(perm, row.CityID) != auth.Allow {
		return row, notFound
	}
	return row, nil
}

// decidePitch — общий каркас решения по полю: право moderate (нет вовсе — ErrForbidden), одна db.InTx с замком поля,
// версия (version nil — не сверяется: решения по фото несут границу «что видел модератор», а не версию), затем fn;
// после коммита — карточка на языке act.Locale.
func (a *Admin) decidePitch(ctx context.Context, act Actor, pitchID uuid.UUID, version *int64,
	fn func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries, row pitchesdb.ReadPitchRow) error,
) (AdminPitch, error) {
	if err := staffFor(act.Staff, PermModerate); err != nil {
		return AdminPitch{}, err
	}
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		row, err := lockedPitch(ctx, tx, act.Staff, PermModerate, pitchID, ErrNotFound)
		if err != nil {
			return err
		}
		if version != nil && row.Version != *version {
			return ErrVersionConflict
		}
		return fn(ctx, tx, pitchesdb.New(tx), row)
	})
	if err != nil {
		return AdminPitch{}, err
	}
	return a.Pitch(ctx, act.Staff, pitchID, act.Locale)
}

// checkSelf — U5 (Р29): связь «сотрудник → учётка игрока», перечитанная портом под замком учётки в транзакции решения
// (R38); совпала с subject — ErrSelfAction; версия учётки ≠ снимку сессии (роль, города, выключение, сброс после
// загрузки сессии) — ErrForbidden. Нет связи (uuid.Nil) не совпадает ни с кем: удалённый автор не даёт ложного U5.
func (a *Admin) checkSelf(ctx context.Context, tx pgx.Tx, st *auth.Staff, subject uuid.UUID) error {
	linked, version, err := a.links.LinkedUser(ctx, tx, st.StaffID)
	if err != nil {
		return fmt.Errorf("pitches: связь сотрудника: %w", err)
	}
	if linked != uuid.Nil && linked == subject {
		return ErrSelfAction
	}
	if version != st.Version {
		return ErrForbidden
	}
	return nil
}

// entry — запись журнала сотрудника: scope_city_id — город поля (журнал модератора своих городов).
func entry(ctx context.Context, st *auth.Staff, action, objectType string, objectID, cityID uuid.UUID) audit.Entry {
	m := approvals.MetaFrom(ctx)
	return audit.Entry{ActorStaffID: st.StaffID, ActorRole: st.Role, ActorLabel: st.Label, Action: action,
		ObjectType: objectType, ObjectID: objectID, ScopeCityID: cityID, IP: m.IP, UserAgent: m.UserAgent}
}

// auditFields — before/after правки без свободного текста (§3.8): fields — имена изменённых полей по алфавиту,
// значения — только нетекстовых (name, address, note — одним именем); цена — с валютой.
func auditFields(f domain.Fields, currency *string, changed []string) map[string]any {
	names := slices.Clone(changed)
	slices.Sort(names)
	m := map[string]any{auditKeyFields: names}
	for _, n := range names {
		switch n {
		case domain.NameSurface:
			m[n] = f.Surface
		case domain.NameKind:
			m[n] = f.Kind
		case domain.NameFormats:
			m[n] = f.Formats
		case domain.NameHasLighting:
			m[n] = f.HasLighting
		case domain.NameHasChangingRooms:
			m[n] = f.HasChangingRooms
		case domain.NameHasParking:
			m[n] = f.HasParking
		case domain.NameBookable:
			m[n] = f.Bookable
		case domain.NameFree:
			m[n] = f.Free
		case domain.NamePricePerHour:
			m[n], m[domain.NameCurrency] = f.PricePerHourMinor, currency
		case domain.NameDistrictID:
			m[n] = f.DistrictID
		case domain.NameLocation:
			m[n] = map[string]float64{"lat": f.Location.Lat, "lon": f.Location.Lon}
		}
	}
	return m
}

// orEmpty — непустой срез для JSON журнала.
func orEmpty(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

// Publish — publishPitch (§7.2, §3.5.1): pending → published (reviewed_* — сотрудник и время), version + 1; фото из
// photoIDs, принадлежащие полю и ещё не просмотренные, отмечаются просмотренными, прочие пропускаются; U5 по автору
// поля; событие published, аудит pitches.published (after — статус, версия, отмеченные фото).
func (a *Admin) Publish(ctx context.Context, act Actor, pitchID uuid.UUID, version int64, photoIDs []uuid.UUID) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, &version, func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if domain.Status(row.Status) != domain.StatusPending {
			return ErrInvalidTransition
		}
		if err := a.checkSelf(ctx, tx, act.Staff, row.SubmittedBy); err != nil {
			return err
		}
		now := a.d.Clock.Now()
		v, err := q.MarkPublished(ctx, pitchesdb.MarkPublishedParams{Now: now, StaffID: act.Staff.StaffID,
			StaffLabel: act.Staff.Label, ID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: публикация: %w", err)
		}
		reviewed, err := a.markReviewed(ctx, q, act.Staff, pitchID, photoIDs)
		if err != nil {
			return err
		}
		if _, err := events.Publish(ctx, Published(PitchRef{ID: pitchID, CityID: row.CityID, Version: v},
			row.SubmittedBy)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionPublished, objectPitch, pitchID, row.CityID)
		e.Before = map[string]any{auditKeyStatus: row.Status}
		e.After = map[string]any{auditKeyStatus: domain.StatusPublished, auditKeyVersion: v,
			auditKeyPhotosReviewed: orEmpty(reviewed)}
		return audit.Write(ctx, e)
	})
}

// markReviewed — отметка «модератор видел» перечисленных фото поля (только непросмотренные этого поля).
func (a *Admin) markReviewed(ctx context.Context, q *pitchesdb.Queries, st *auth.Staff, pitchID uuid.UUID,
	photoIDs []uuid.UUID,
) ([]uuid.UUID, error) {
	if len(photoIDs) == 0 {
		return nil, nil
	}
	ids, err := q.MarkPhotosReviewed(ctx, pitchesdb.MarkPhotosReviewedParams{Now: a.d.Clock.Now(),
		StaffID: st.StaffID, StaffLabel: st.Label, PitchID: pitchID, ObjectIds: photoIDs})
	if err != nil {
		return nil, fmt.Errorf("pitches: отметка фото: %w", err)
	}
	return ids, nil
}

// Reject — rejectPitch (§7.2, §3.5, Р20): pending → rejected (reviewed_* — кто отклонил, код и комментарий автору;
// other без комментария — 422 body.comment required), строки фото удаляются (жалобы — каскадом), объекты media
// открепляются; U5 по автору; событие rejected {reason_code}; аудит — комментарий только в reason.
func (a *Admin) Reject(ctx context.Context, act Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, &in.Version, func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if domain.Status(row.Status) != domain.StatusPending {
			return ErrInvalidTransition
		}
		comment, fe := domain.CheckDecisionComment(in.ReasonCode, in.Comment)
		if fe != nil {
			return fe
		}
		if err := a.checkSelf(ctx, tx, act.Staff, row.SubmittedBy); err != nil {
			return err
		}
		v, err := q.MarkRejected(ctx, pitchesdb.MarkRejectedParams{Now: a.d.Clock.Now(), StaffID: act.Staff.StaffID,
			StaffLabel: act.Staff.Label, RejectCode: in.ReasonCode, RejectComment: comment, ID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: отклонение: %w", err)
		}
		objs, err := q.DeletePitchPhotos(ctx, pitchID)
		if err != nil {
			return fmt.Errorf("pitches: фото отклонённого: %w", err)
		}
		for _, oid := range objs {
			if err := a.d.MediaTx.DetachInTx(ctx, tx, oid, photoOwner(pitchID)); err != nil {
				return err
			}
		}
		if _, err := events.Publish(ctx, Rejected(PitchRef{ID: pitchID, CityID: row.CityID, Version: v},
			row.SubmittedBy, in.ReasonCode)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionRejected, objectPitch, pitchID, row.CityID)
		e.Before = map[string]any{auditKeyStatus: row.Status}
		e.After = map[string]any{auditKeyStatus: domain.StatusRejected, auditKeyReasonCode: in.ReasonCode,
			auditKeyVersion: v, auditKeyPhotosDetached: len(objs)}
		if comment != nil {
			e.Reason = *comment
		}
		return audit.Write(ctx, e)
	})
}

// Update — updatePitchAdmin (§3.8): поля pending и published (иначе ErrInvalidTransition), правила §3.3 и проверки
// города только для присланного (mergeChecked); ничего не изменилось — без записи, события и аудита (R10); иначе
// version + 1, событие changed {fields, moderator}, аудит pitches.updated без свободного текста (auditFields).
func (a *Admin) Update(ctx context.Context, act Actor, pitchID uuid.UUID, version int64, p domain.Patch) (AdminPitch, error) {
	if err := staffFor(act.Staff, PermModerate); err != nil {
		return AdminPitch{}, err
	}
	// город поля — до транзакции (geo.City — вне неё; город поля не меняется); нет поля — тот же 404 под замком
	cityID, err := pitchesdb.New(a.d.DB).PitchCity(ctx, pitchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminPitch{}, ErrNotFound
	}
	if err != nil {
		return AdminPitch{}, fmt.Errorf("pitches: город поля: %w", err)
	}
	city, err := a.cityOf(ctx, cityID, "")
	if err != nil {
		return AdminPitch{}, err
	}
	return a.decidePitch(ctx, act, pitchID, &version, func(ctx context.Context, _ pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if s := domain.Status(row.Status); s != domain.StatusPending && s != domain.StatusPublished {
			return ErrInvalidTransition
		}
		next, changed, currency, err := mergeChecked(row, p, city)
		if err != nil || len(changed) == 0 {
			return err
		}
		v, err := q.UpdatePitchFields(ctx, updateParams(pitchID, next, currency, a.App))
		if err != nil {
			return fmt.Errorf("pitches: правка модератора: %w", err)
		}
		if _, err := events.Publish(ctx, Changed(PitchRef{ID: pitchID, CityID: row.CityID, Version: v}, changed,
			SourceModerator)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionUpdated, objectPitch, pitchID, row.CityID)
		e.Before = auditFields(fieldsOf(row), row.Currency, changed)
		after := auditFields(next, currency, changed)
		after[auditKeyVersion] = v
		e.After = after
		return audit.Write(ctx, e)
	})
}

// Close — closePitch (§3.8, §3.4 п. 5): published → closed (код причины; other — комментарий обязателен, он только в
// reason аудита); открытые предложения → closed (decided_at, version + 1) и по каждому edit_decided {closed}; событие
// closed. U5 нет: закрытие — о месте, а не о себе.
func (a *Admin) Close(ctx context.Context, act Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, &in.Version, func(ctx context.Context, _ pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if domain.Status(row.Status) != domain.StatusPublished {
			return ErrInvalidTransition
		}
		comment, fe := domain.CheckDecisionComment(in.ReasonCode, in.Comment)
		if fe != nil {
			return fe
		}
		now := a.d.Clock.Now()
		v, err := q.MarkClosed(ctx, pitchesdb.MarkClosedParams{Now: now, CloseCode: in.ReasonCode, ID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: закрытие: %w", err)
		}
		closed, err := q.CloseOpenProposals(ctx, pitchesdb.CloseOpenProposalsParams{Now: now, PitchID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: предложения закрытого поля: %w", err)
		}
		for _, c := range closed {
			if _, err := events.Publish(ctx, EditDecided(ProposalRef{ID: c.ID, Version: c.Version}, pitchID,
				c.ProposedBy, DecisionClosed, nil)); err != nil {
				return err
			}
		}
		if _, err := events.Publish(ctx, Closed(PitchRef{ID: pitchID, CityID: row.CityID, Version: v},
			in.ReasonCode)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionClosed, objectPitch, pitchID, row.CityID)
		e.Before = map[string]any{auditKeyStatus: row.Status}
		e.After = map[string]any{auditKeyStatus: domain.StatusClosed, auditKeyReasonCode: in.ReasonCode,
			auditKeyVersion: v, auditKeyProposalsClosed: len(closed)}
		if comment != nil {
			e.Reason = *comment
		}
		return audit.Write(ctx, e)
	})
}

// decideProposal — каркас решения по предложению: право moderate; поле предложения — отдельным чтением без замка
// (нет — ErrProposalNotFound); одна db.InTx: FOR UPDATE поля (чужой город — ErrProposalNotFound) → FOR UPDATE
// предложения → не pending — ErrProposalClosed → U5 по автору предложения → fn; после коммита — предложение.
// Порядок «предложение раньше поля» запрещён (§3.13: accept ∥ close дали бы 40P01).
func (a *Admin) decideProposal(ctx context.Context, act Actor, proposalID uuid.UUID, before func(cityID uuid.UUID) error,
	fn func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries, row pitchesdb.ReadPitchRow,
		p pitchesdb.LockProposalRow) error,
) (AdminProposal, error) {
	if err := staffFor(act.Staff, PermModerate); err != nil {
		return AdminProposal{}, err
	}
	pq := pitchesdb.New(a.d.DB)
	pitchID, err := pq.ProposalPitch(ctx, proposalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminProposal{}, ErrProposalNotFound
	}
	if err != nil {
		return AdminProposal{}, fmt.Errorf("pitches: поле предложения: %w", err)
	}
	if before != nil {
		cityID, err := pq.PitchCity(ctx, pitchID)
		if err != nil {
			return AdminProposal{}, fmt.Errorf("pitches: город поля: %w", err)
		}
		if err := before(cityID); err != nil {
			return AdminProposal{}, err
		}
	}
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		row, err := lockedPitch(ctx, tx, act.Staff, PermModerate, pitchID, ErrProposalNotFound)
		if err != nil {
			return err
		}
		q := pitchesdb.New(tx)
		p, err := q.LockProposal(ctx, proposalID)
		if err != nil {
			return fmt.Errorf("pitches: замок предложения: %w", err)
		}
		if ProposalStatus(p.Status) != ProposalPending {
			return ErrProposalClosed
		}
		return fn(ctx, tx, q, row, p)
	})
	if err != nil {
		return AdminProposal{}, err
	}
	return a.Proposal(ctx, act.Staff, proposalID)
}

// AcceptProposal — acceptPitchEditProposal (§7.2, §3.4 п. 3): предложение pending (иначе ErrProposalClosed), поле
// published (иначе ErrInvalidTransition), версия поля = pitchVersion (иначе ErrVersionConflict), U5; хранимые changes
// — domain.ParsePatch (не разобрались — сбой 500), Diff к текущему пуст — ErrNothingToChange; правила §3.3 заново на
// слитом (стоп-лист мог измениться; FieldError — корень отдаёт по body.changes.<поле>), город — только для
// присланного, валюта — страны сейчас (mergeChecked); поле version + 1, предложение accepted; события changed
// {fields, proposal} и edit_decided {accepted}; аудит pitches.proposal_accepted без текста.
func (a *Admin) AcceptProposal(ctx context.Context, act Actor, proposalID uuid.UUID, pitchVersion int64) (AdminProposal, error) {
	var city *geo.CityDetails // город поля — до транзакции (geo.City вне неё)
	return a.decideProposal(ctx, act, proposalID, func(cityID uuid.UUID) error {
		var err error
		city, err = a.cityOf(ctx, cityID, "")
		return err
	}, func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries, row pitchesdb.ReadPitchRow,
		p pitchesdb.LockProposalRow,
	) error {
		if domain.Status(row.Status) != domain.StatusPublished {
			return ErrInvalidTransition
		}
		if row.Version != pitchVersion {
			return ErrVersionConflict
		}
		if err := a.checkSelf(ctx, tx, act.Staff, p.ProposedBy); err != nil {
			return err
		}
		patch, fe := domain.ParsePatch(p.Changes)
		if fe != nil {
			// не %w: *domain.FieldError корень отдал бы клиенту как 422, а это сбой хранимого
			return fmt.Errorf("pitches: changes предложения %s: %s", proposalID, fe.Error())
		}
		diff := domain.Diff(fieldsOf(row), patch)
		if diff.Empty() {
			return ErrNothingToChange
		}
		next, changed, currency, err := mergeChecked(row, diff, city)
		if err != nil {
			return err
		}
		v, err := q.UpdatePitchFields(ctx, updateParams(row.ID, next, currency, a.App))
		if err != nil {
			return fmt.Errorf("pitches: принятие предложения: %w", err)
		}
		pv, err := q.MarkProposalAccepted(ctx, pitchesdb.MarkProposalAcceptedParams{StaffID: act.Staff.StaffID,
			StaffLabel: act.Staff.Label, Now: a.d.Clock.Now(), ID: proposalID})
		if err != nil {
			return fmt.Errorf("pitches: решение предложения: %w", err)
		}
		if _, err := events.Publish(ctx, Changed(PitchRef{ID: row.ID, CityID: row.CityID, Version: v}, changed,
			SourceProposal)); err != nil {
			return err
		}
		if _, err := events.Publish(ctx, EditDecided(ProposalRef{ID: proposalID, Version: pv}, row.ID, p.ProposedBy,
			DecisionAccepted, nil)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionProposalAccepted, objectProposal, proposalID, row.CityID)
		e.Before = auditFields(fieldsOf(row), row.Currency, changed)
		after := auditFields(next, currency, changed)
		after[auditKeyPitchID], after[auditKeyPitchVersion] = row.ID, v
		e.After = after
		return audit.Write(ctx, e)
	})
}

// RejectProposal — rejectPitchEditProposal (§7.2): предложение pending (иначе ErrProposalClosed), U5; other без
// комментария — 422 body.comment required; код и комментарий автору, событие edit_decided {rejected, reason_code};
// аудит pitches.proposal_rejected — комментарий только в reason.
func (a *Admin) RejectProposal(ctx context.Context, act Actor, proposalID uuid.UUID, in Reason) (AdminProposal, error) {
	return a.decideProposal(ctx, act, proposalID, nil, func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow, p pitchesdb.LockProposalRow,
	) error {
		if err := a.checkSelf(ctx, tx, act.Staff, p.ProposedBy); err != nil {
			return err
		}
		comment, fe := domain.CheckDecisionComment(in.ReasonCode, in.Comment)
		if fe != nil {
			return fe
		}
		pv, err := q.MarkProposalRejected(ctx, pitchesdb.MarkProposalRejectedParams{StaffID: act.Staff.StaffID,
			StaffLabel: act.Staff.Label, RejectCode: in.ReasonCode, Comment: comment, Now: a.d.Clock.Now(),
			ID: proposalID})
		if err != nil {
			return fmt.Errorf("pitches: отклонение предложения: %w", err)
		}
		code := in.ReasonCode
		if _, err := events.Publish(ctx, EditDecided(ProposalRef{ID: proposalID, Version: pv}, row.ID, p.ProposedBy,
			DecisionRejected, &code)); err != nil {
			return err
		}
		e := entry(ctx, act.Staff, ActionProposalRejected, objectProposal, proposalID, row.CityID)
		e.Before = map[string]any{auditKeyStatus: p.Status}
		e.After = map[string]any{auditKeyStatus: ProposalRejected, auditKeyReasonCode: code, auditKeyPitchID: row.ID}
		if comment != nil {
			e.Reason = *comment
		}
		return audit.Write(ctx, e)
	})
}
