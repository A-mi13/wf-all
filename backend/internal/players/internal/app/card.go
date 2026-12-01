package app

import (
	"context"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/internal/store/playersdb"
)

// Card — карточка игрока для вошедшего (спека §3.3, ревью плана I2) в одной транзакции чтения: нет игрока, скрыт
// (pending_deletion, deleted) или забанен — ErrNotFound до портов; сам — own; любой порт «по делу» ответил true —
// related (полная карточка и у публичного); is_public (players_read_profiles) — public; иначе ErrNotFound. Ошибка порта —
// сбой (500), не 404. Город — geo после транзакции.
func (a *App) Card(ctx context.Context, viewerID, playerID uuid.UUID, locale string) (Card, error) {
	var (
		r      playersdb.ReadPlayerRow
		access string
	)
	err := a.readTx(ctx, func(tx pgx.Tx) error {
		var err error
		if r, err = readVisible(ctx, tx, playerID); err != nil {
			return err
		}
		if viewerID == playerID {
			access = AccessOwn
			return nil
		}
		for _, p := range a.d.CardAccess {
			ok, err := p.Related(ctx, tx, viewerID, playerID)
			if err != nil {
				return fmt.Errorf("players: порт %s: %w", p.Name(), err)
			}
			if ok {
				access = AccessRelated
				return nil
			}
		}
		if !r.IsPublic {
			return ErrNotFound
		}
		access = AccessPublic
		return nil
	})
	if err != nil {
		return Card{}, err
	}
	city, err := a.city(ctx, r.CityID, locale)
	if err != nil {
		return Card{}, err
	}
	levels := map[string]domain.Access{AccessOwn: domain.AccessOwn, AccessRelated: domain.AccessRelated,
		AccessPublic: domain.AccessPublic}
	return Card{UserID: playerID, Access: access, Card: domain.Project(stateOf(r), r.Nickname, city, ageOf(r),
		levels[access], publicFields(r.PublicFields))}, nil
}

// readVisible — игрок для карточки: нет, скрыт или забанен — ErrNotFound (единый ответ).
func readVisible(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (playersdb.ReadPlayerRow, error) {
	r, err := playersdb.New(tx).ReadPlayer(ctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return r, ErrNotFound
	case err != nil:
		return r, fmt.Errorf("players: карточка: %w", err)
	case r.Hidden || r.Status == playersdb.UserStatusBanned:
		return r, ErrNotFound
	}
	return r, nil
}

// PublicCard — карточка гостя по нику (спека §3.6): неверная форма — ErrNotFound без запроса к базе; ник — через
// identity.ResolveNickname (текущий в любой форме записи, прежний из живого карантина живого владельца); не публичен —
// ErrNotFound. Ник в ответе — текущий, ViaOldNickname — найден по прежнему. Не разрешённый ник читается тем же запросом
// (uuid.Nil): работа с базой на ветках 404 одинакова.
func (a *App) PublicCard(ctx context.Context, nickname, locale string) (PublicCard, error) {
	if !nicknameForm(nickname) {
		return PublicCard{}, ErrNotFound
	}
	var (
		r       playersdb.ReadPlayerRow
		current bool
	)
	err := a.readTx(ctx, func(tx pgx.Tx) error {
		uid, cur, ok, err := identity.ResolveNickname(ctx, tx, nickname)
		if err != nil {
			return err
		}
		if !ok {
			uid = uuid.Nil
		}
		current = cur
		r, err = playersdb.New(tx).ReadPlayer(ctx, uid)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("players: публичная карточка: %w", err)
		case !r.IsPublic:
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return PublicCard{}, err
	}
	city, err := a.city(ctx, r.CityID, locale)
	if err != nil {
		return PublicCard{}, err
	}
	return PublicCard{Card: domain.Project(stateOf(r), r.Nickname, city, ageOf(r), domain.AccessPublic,
		publicFields(r.PublicFields)), ViaOldNickname: !current}, nil
}

// Пределы формы ника (спека identity §5.8): 3–20 символов после NFKC, буквы, цифры, «_», «.», «-». Проверка не строже
// правил identity — она лишь отсекает заведомо чужое до запроса к базе (остальное решает ResolveNickname).
const (
	nickMin = 3
	nickMax = 20
)

// nicknameForm — ник ссылки может быть ником.
func nicknameForm(s string) bool {
	s = norm.NFKC.String(s)
	if n := utf8.RuneCountInString(s); n < nickMin || n > nickMax {
		return false
	}
	for _, c := range s {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// city — город карточки: нет города или он не виден (страна выключена) — nil; прочие ошибки geo — сбой.
func (a *App) city(ctx context.Context, cityID *uuid.UUID, locale string) (*domain.CityRef, error) {
	if cityID == nil {
		return nil, nil
	}
	c, err := a.d.Geo.City(ctx, *cityID, locale)
	if errors.Is(err, geo.ErrCityNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("players: город карточки: %w", err)
	}
	return &domain.CityRef{ID: c.ID, Slug: c.Slug, Name: c.Name}, nil
}

// ProfileComplete — профиль заполнен (порт капитанства §10.2) в транзакции вызывающего; строки нет — false.
func ProfileComplete(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (bool, error) {
	ok, err := playersdb.New(tx).ProfileComplete(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("players: заполненность профиля: %w", err)
	}
	return ok, nil
}
