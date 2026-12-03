package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/internal/store/playersdb"
)

// Действия журнала согласий (CHECK player_public_consents_action).
const (
	actionGranted       = "granted"
	actionFieldsChanged = "fields_changed"
	actionRevoked       = "revoked"
)

// SetVisibility — показ всем и журнал согласий (спека §3.4) в одной db.InTx: заготовка → FOR UPDATE → проверки по
// порядку (отзыв; флаг; совершеннолетие и заполненность — в той же транзакции после замка; версия согласия; набор
// полей) → то же состояние — без записи → запись профиля, строка журнала (действие — из состояния под замком), событие
// visibility_changed. Отзыв — без условий, набор полей сохраняется.
func (a *App) SetVisibility(ctx context.Context, userID uuid.UUID, in VisibilityInput) (Profile, error) {
	client := playersdb.ClientKind(in.Client)
	if client != playersdb.ClientKindMobile && client != playersdb.ClientKindWeb {
		return Profile{}, fmt.Errorf("players: клиент журнала %q не mobile|web", in.Client)
	}
	var out Profile
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := a.lock(ctx, tx, userID)
		if err != nil {
			return err
		}
		ch, err := a.visibilityChange(ctx, tx, cur, in)
		if err != nil {
			return err
		}
		if ch.action != "" {
			if err := a.writeVisibility(ctx, tx, userID, client, ch); err != nil {
				return err
			}
		}
		out, err = a.loadProfile(ctx, tx, userID)
		return err
	})
	return out, err
}

// visibilityChange — что записать: пустое action — то же состояние (ничего не пишется).
type visibilityChange struct {
	action  string
	version *string // nil — отзыв
	fields  []string
}

func (a *App) visibilityChange(ctx context.Context, tx pgx.Tx, cur playersdb.LockProfileRow,
	in VisibilityInput) (visibilityChange, error) {
	if !in.Public {
		if cur.PublicSince == nil {
			return visibilityChange{}, nil
		}
		return visibilityChange{action: actionRevoked, fields: append([]string{}, cur.PublicFields...)}, nil
	}
	on, err := publicEnabled(ctx, tx)
	if err != nil {
		return visibilityChange{}, err
	}
	if !on {
		return visibilityChange{}, ErrPublicDisabled
	}
	// совершеннолетие — из identity_read_users отдельным оператором после замка (новый снимок)
	r, err := playersdb.New(tx).ReadPlayer(ctx, cur.UserID)
	if err != nil {
		return visibilityChange{}, fmt.Errorf("players: игрок для показа всем: %w", err)
	}
	switch {
	case !r.Adult:
		return visibilityChange{}, ErrPublicNotAllowed
	case cur.PrimaryPosition == nil:
		return visibilityChange{}, ErrProfileIncomplete
	case a.d.Consent.Version == "" || in.ConsentVersion != a.d.Consent.Version:
		return visibilityChange{}, ErrConsentOutdated
	}
	if err := domain.ValidPublicFields(in.Fields); err != nil {
		return visibilityChange{}, err
	}
	fields := make([]string, 0, len(in.Fields))
	for _, f := range in.Fields {
		fields = append(fields, string(f))
	}
	ch := visibilityChange{action: actionGranted, version: &in.ConsentVersion, fields: fields}
	if cur.PublicSince != nil {
		if *cur.PublicConsentVersion == in.ConsentVersion && sameSet(cur.PublicFields, fields) {
			return visibilityChange{}, nil
		}
		ch.action = actionFieldsChanged
	}
	return ch, nil
}

// sameSet — наборы полей равны без учёта порядка (повторов нет — ValidPublicFields и CHECK).
func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// writeVisibility — профиль, строка журнала и событие (порядок: журнал после профиля, событие последним).
func (a *App) writeVisibility(ctx context.Context, tx pgx.Tx, userID uuid.UUID, client playersdb.ClientKind,
	ch visibilityChange) error {
	q := playersdb.New(tx)
	now := a.d.Clock.Now()
	var since *time.Time
	if ch.version != nil {
		since = &now // дата последнего согласия: включение и смена набора или версии
	}
	version, err := q.UpdateVisibility(ctx, playersdb.UpdateVisibilityParams{PublicSince: since,
		ConsentVersion: ch.version, PublicFields: ch.fields, Now: now, UserID: userID})
	if err != nil {
		return fmt.Errorf("players: запись видимости: %w", err)
	}
	if err := q.InsertConsent(ctx, playersdb.InsertConsentParams{ID: id.New(), UserID: userID, Action: ch.action,
		ConsentVersion: ch.version, PublicFields: ch.fields, ClientKind: client, CreatedAt: now}); err != nil {
		return fmt.Errorf("players: журнал согласий: %w", err)
	}
	_, err = events.Publish(ctx, VisibilityChanged(ProfileRef{UserID: userID, Version: version}, ch.version != nil))
	return err
}
