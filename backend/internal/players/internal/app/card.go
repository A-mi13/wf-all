package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// Card — карточка игрока для вошедшего (спека players §3.3, спека teams §10.2, П10, план teams R5) в одной транзакции
// чтения: нет игрока, скрыт (pending_deletion, deleted) или забанен — ErrNotFound до портов; сам — own, порты не
// спрашиваются; иначе — наибольший из уровней всех портов «по делу» и public (если is_public в players_read_profiles):
// core < public < related. Никто не дал уровня — ErrNotFound. Ошибка порта или значение вне AccessNone | AccessCore |
// AccessRelated — сбой с именем порта (500, fail-closed), не 404: спрашиваются все порты. Город — geo после транзакции.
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
		access = AccessNone
		for _, p := range a.d.CardAccess {
			level, err := p.Access(ctx, tx, viewerID, playerID)
			if err != nil {
				return fmt.Errorf("players: порт %s: %w", p.Name(), err)
			}
			if !slices.Contains(portLevels, level) {
				return fmt.Errorf("players: порт %s: неизвестный уровень доступа %q", p.Name(), level)
			}
			access = higher(access, level)
		}
		if r.IsPublic {
			access = higher(access, AccessPublic)
		}
		if access == AccessNone {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Card{}, err
	}
	city, err := a.city(ctx, r.CityID, locale)
	if err != nil {
		return Card{}, err
	}
	return Card{UserID: playerID, Access: access, Card: domain.Project(stateOf(r), r.Nickname, city, ageOf(r),
		levels[access], publicFields(r.PublicFields))}, nil
}

// portLevels — значения, которыми отвечает порт CardAccess; own и public порт не выдаёт.
var portLevels = []string{AccessNone, AccessCore, AccessRelated}

// levels — значения access и уровни domain: порядок domain.Access — старшинство.
var levels = map[string]domain.Access{AccessNone: domain.AccessNone, AccessCore: domain.AccessCore,
	AccessPublic: domain.AccessPublic, AccessRelated: domain.AccessRelated, AccessOwn: domain.AccessOwn}

// higher — старший из двух известных значений access.
func higher(a, b string) string {
	if levels[b] > levels[a] {
		return b
	}
	return a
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

// nickMax — предел ника ссылки в символах после NFKC (maxLength пути контракта getPublicPlayerCard).
const nickMax = 64

// nicknameForm — дешёвые границы ника ссылки до запроса к базе: не пусто, корректный UTF-8 (иначе Postgres ответит
// 22021 — 500), не длиннее nickMax после NFKC, без управляющих символов. Правила формы ника identity (§5.8) здесь не
// повторяются: ник любой письменности, в том числе с комбинирующими знаками, и ники до правил 0025 решает
// ResolveNickname (единый 404; раунд 1 ревью Task 4).
func nicknameForm(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	s = norm.NFKC.String(s)
	if utf8.RuneCountInString(s) > nickMax {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) {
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
