package teams_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/players"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// access — уровень порта teams.related для пары в транзакции под ролью api.
func (e *env) access(t *testing.T, viewer, player uuid.UUID) string {
	t.Helper()
	var level string
	if err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		level, err = teams.RelatedAccess().Access(ctx, tx, viewer, player)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return level
}

// Порт teams.related (спека §10.2, Р47, П10, R5; ревью плана I5): общий активный состав неархивной команды — related;
// капитан и вице видят заявителя (source request и link) — related; приглашённого — none; просроченная заявка — none;
// бывший соигрок и распущенная команда — none. П10 fail-closed: игрок не adult (и возраст неизвестен), смотрящий не
// доказанно несовершеннолетний (возраст неизвестен или взрослый) — core; 15-летний смотрит взрослого — related.
// Через players.Card собранного сервиса — access core без необязательных полей.
func TestRelatedAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	kid := func(nick string) uuid.UUID {
		return e.user(t, teamstest.User{Nick: nick, CityID: e.city, Birth: teamstest.Born(15)})
	}
	noCity := func(nick string) uuid.UUID { return e.user(t, teamstest.User{Nick: nick}) }

	// соигроки
	squad, capS := e.squad(t, "ra_cap", teamstest.Team{})
	a, b, kidMate, cityless, former := e.player(t, "ra_a"), e.player(t, "ra_b"), kid("ra_kid"), noCity("ra_nocity"),
		e.player(t, "ra_former")
	for _, uid := range []uuid.UUID{a, b, kidMate, cityless, former} {
		e.member(t, squad, uid, "member")
	}
	e.exec(t, `UPDATE team_members SET status = 'left', left_at = now(), leave_reason = 'self' WHERE team_id = $1
		AND user_id = $2`, squad, former)
	kid2 := kid("ra_kid2")
	e.member(t, squad, kid2, "member")

	// заявители и приглашённый
	recruit, capR := e.squad(t, "ra_capr", teamstest.Team{})
	vice := e.player(t, "ra_vice")
	e.member(t, recruit, vice, "vice")
	applicant, viaLink, invited, expired, kidApp := e.player(t, "ra_app"), e.player(t, "ra_link"),
		e.player(t, "ra_inv"), e.player(t, "ra_exp"), kid("ra_kidapp")
	e.request(t, recruit, applicant, time.Time{})
	e.request(t, recruit, kidApp, time.Time{})
	if out, err := s.JoinByInvite(ctx, viaLink, e.linkCode(t, recruit, capR, "request", time.Time{}), nil); err != nil ||
		!out.Created {
		t.Fatalf("заявка по ссылке: %v", err)
	}
	e.invitation(t, recruit, invited, capR, time.Time{})
	e.request(t, recruit, expired, time.Now().UTC().Add(-time.Minute))

	// капитан без города (возраст неизвестен) и заявитель 15 лет
	capNoCity := noCity("ra_capnc")
	ncTeam := e.team(t, teamstest.Team{CaptainID: capNoCity})
	kidApp2 := kid("ra_kidapp2")
	e.request(t, ncTeam, kidApp2, time.Time{})

	// распущенная команда: бывшие соигроки
	gone, _ := e.squad(t, "ra_capg", teamstest.Team{Status: "archived"})
	g1, g2 := e.player(t, "ra_g1"), e.player(t, "ra_g2")
	e.member(t, gone, g1, "member")
	e.member(t, gone, g2, "member")

	for _, c := range []struct {
		name           string
		viewer, player uuid.UUID
		want           string
	}{
		{"соигроки", a, b, players.AccessRelated},
		{"капитан — соигрока", capS, a, players.AccessRelated},
		{"капитан — заявителя (request)", capR, applicant, players.AccessRelated},
		{"вице — заявителя (link)", vice, viaLink, players.AccessRelated},
		{"капитан — приглашённого", capR, invited, players.AccessNone},
		{"капитан — просроченного заявителя", capR, expired, players.AccessNone},
		{"бывший соигрок", a, former, players.AccessNone},
		{"распущенная команда", g1, g2, players.AccessNone},
		{"посторонний", applicant, a, players.AccessNone},
		{"взрослый капитан — заявитель 15", capR, kidApp, players.AccessCore},
		{"капитан без города — заявитель 15", capNoCity, kidApp2, players.AccessCore},
		{"соигрок без города — соигрок 15", cityless, kidMate, players.AccessCore},
		{"взрослый — соигрок без города", a, cityless, players.AccessCore},
		{"15 лет — взрослый соигрок", kidMate, a, players.AccessRelated},
		{"15 лет — соигрок 15", kidMate, kid2, players.AccessRelated},
	} {
		if got := e.access(t, c.viewer, c.player); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.want)
		}
	}

	e.exec(t, `UPDATE player_profiles SET height_cm = 170, motto = 'Вперёд', show_age = true WHERE user_id = $1`, kidApp)
	card, err := players.New(players.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as),
		CardAccess: []players.CardAccess{teams.RelatedAccess()}}).Card(ctx, capR, kidApp, "ru")
	if err != nil || card.Access != players.AccessCore || card.HeightCM != nil || card.Motto != nil ||
		card.AgeYears != nil || card.Nickname != "ra_kidapp" {
		t.Fatalf("карточка через players.Card: %v %+v", err, card)
	}
}
