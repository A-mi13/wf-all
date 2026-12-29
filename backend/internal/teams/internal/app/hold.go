package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// TeamHold — команда матча под замком (спека matches §2, Р24). CaptainLive и LiveViceID — живые: не в периоде удаления
// и без живого бана login; вице нет или он не живой — nil.
type TeamHold struct {
	TeamID, CityID uuid.UUID
	Status         string
	PauseReason    *string
	CaptainID      uuid.UUID
	CaptainLive    bool
	LiveViceID     *uuid.UUID
	PrimaryFormat  string
	MinAge, MaxAge *int16
	Version        int64
}

// HoldTeam — строка команды FOR SHARE отдельным оператором, затем факты под замком: бан и период удаления лежат в
// таблицах identity, и общий с замком оператор отдал бы их из снимка до ожидания. Нет команды — ErrNotFound.
func HoldTeam(ctx context.Context, tx pgx.Tx, teamID uuid.UUID) (TeamHold, error) {
	q := teamsdb.New(tx)
	if _, err := q.ShareTeam(ctx, teamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TeamHold{}, ErrNotFound
		}
		return TeamHold{}, fmt.Errorf("teams: замок команды матча: %w", err)
	}
	f, err := q.HoldTeamFacts(ctx, teamID)
	if err != nil {
		return TeamHold{}, fmt.Errorf("teams: факты команды матча: %w", err)
	}
	h := TeamHold{TeamID: f.ID, CityID: f.CityID, Status: f.Status, PauseReason: f.PauseReason, CaptainID: f.CaptainID,
		CaptainLive: f.CaptainLive, PrimaryFormat: f.PrimaryFormat, MinAge: f.MinAge, MaxAge: f.MaxAge, Version: f.Version}
	if f.ViceLive {
		h.LiveViceID = f.ViceCaptainID
	}
	return h, nil
}

// Leader — userID ведёт матчи команды (спека matches §3.1): у active — живой капитан или живой вице, на паузе
// captain_away — живой капитан, на прочих паузах — живой вице; у архивной — никто.
func (h TeamHold) Leader(userID uuid.UUID) bool {
	captain := h.CaptainLive && userID == h.CaptainID
	vice := h.LiveViceID != nil && userID == *h.LiveViceID
	switch {
	case h.Status == domain.StatusActive:
		return captain || vice
	case h.away():
		return captain
	case h.Status == domain.StatusPaused:
		return vice
	}
	return false
}

// HasLeader — false у «хозяев без ведущего» (спека matches §3.9): архив либо пауза, кроме captain_away, без живого вице.
// Живость капитана здесь не спрашивается: бан и удаление доходят до команды паузой (teams.captaincy), и до неё матчи не
// отменяются.
func (h TeamHold) HasLeader() bool {
	return h.Status == domain.StatusActive || h.away() ||
		h.Status == domain.StatusPaused && h.LiveViceID != nil
}

// CanCreate — создавать, публиковать, переносить и бросать вызов может только active (спека matches §3.1).
func (h TeamHold) CanCreate() bool { return h.Status == domain.StatusActive }

func (h TeamHold) away() bool {
	return h.Status == domain.StatusPaused && h.PauseReason != nil && *h.PauseReason == domain.PauseCaptainAway
}
