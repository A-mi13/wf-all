package domain

import (
	"slices"
	"testing"
	"time"
)

// TestPauseReasonOrder — порядок причин паузы R13: удалён (или скрыт) → бан → нет допуска или ограничение captain →
// «пропал» → активна.
func TestPauseReasonOrder(t *testing.T) {
	cases := []struct {
		name string
		f    CaptainFacts
		want string
	}{
		{"удалён и бан", CaptainFacts{Deleted: true, Hidden: true, Banned: true, BannedForever: true}, PauseCaptainDeleted},
		{"скрыт", CaptainFacts{Hidden: true, PermitLive: true}, PauseCaptainDeleted},
		{"бан без допуска", CaptainFacts{Banned: true, Away: true}, PauseCaptainBanned},
		{"без допуска и пропал", CaptainFacts{Away: true}, PauseCaptainPermitRevoked},
		{"ограничение captain при допуске", CaptainFacts{PermitLive: true, CaptainRestricted: true, Away: true},
			PauseCaptainPermitRevoked},
		{"только пропал", CaptainFacts{PermitLive: true, Away: true}, PauseCaptainAway},
		{"ничего", CaptainFacts{PermitLive: true}, ""},
	}
	for _, c := range cases {
		if got := PauseReason(c.f); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.want)
		}
	}
}

// TestAbandoned — авто-архив (П9): удалён или бессрочный бан и никого из активных не скрытых, кроме капитана.
func TestAbandoned(t *testing.T) {
	cases := []struct {
		name   string
		f      CaptainFacts
		others int
		want   bool
	}{
		{"удалён и 0", CaptainFacts{Deleted: true, Hidden: true}, 0, true},
		{"удалён и 1", CaptainFacts{Deleted: true, Hidden: true}, 1, false},
		{"бессрочный бан и 0", CaptainFacts{Banned: true, BannedForever: true, PermitLive: true}, 0, true},
		{"бан со сроком и 0", CaptainFacts{Banned: true, PermitLive: true}, 0, false},
		{"скрыт и 0 (отмена вернёт)", CaptainFacts{Hidden: true, PermitLive: true}, 0, false},
		{"активен и 0", CaptainFacts{PermitLive: true}, 0, false},
	}
	for _, c := range cases {
		if got := Abandoned(c.f, c.others); got != c.want {
			t.Errorf("%s: %v, ждали %v", c.name, got, c.want)
		}
	}
}

// TestCaptainCandidacy — причины кандидата по отдельности и в порядке not_member, banned, restricted,
// captain_elsewhere_in_city, no_permit (Р53).
func TestCaptainCandidacy(t *testing.T) {
	ok := CandidateFacts{ActiveMember: true, PermitLive: true}
	with := func(f func(*CandidateFacts)) CandidateFacts { c := ok; f(&c); return c }
	cases := []struct {
		name string
		f    CandidateFacts
		want []string
	}{
		{"может", ok, nil},
		{"не член", with(func(c *CandidateFacts) { c.ActiveMember = false }), []string{CandidacyNotMember}},
		{"скрыт", with(func(c *CandidateFacts) { c.Hidden = true }), []string{CandidacyNotMember}},
		{"бан", with(func(c *CandidateFacts) { c.Banned = true }), []string{CandidacyBanned}},
		{"ограничение", with(func(c *CandidateFacts) { c.CaptainRestricted = true }), []string{CandidacyRestricted}},
		// капитан другой неархивной команды города, в том числе приостановленной captain_permit_revoked (Р53)
		{"капитан в городе", with(func(c *CandidateFacts) { c.CaptainElsewhere = true }),
			[]string{CandidacyCaptainElsewhere}},
		{"без допуска", with(func(c *CandidateFacts) { c.PermitLive = false }), []string{CandidacyNoPermit}},
		{"все", CandidateFacts{Hidden: true, Banned: true, CaptainRestricted: true, CaptainElsewhere: true},
			[]string{CandidacyNotMember, CandidacyBanned, CandidacyRestricted, CandidacyCaptainElsewhere,
				CandidacyNoPermit}},
		{"ограничение и без допуска", with(func(c *CandidateFacts) { c.CaptainRestricted = true; c.PermitLive = false }),
			[]string{CandidacyRestricted, CandidacyNoPermit}},
	}
	for _, c := range cases {
		if got := CaptainCandidacy(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, ждали %v", c.name, got, c.want)
		}
	}
}

// TestClaimBasisBounds — Review Focus 5 (R16, ревью плана I7): пауза без капитана — team_paused всегда; иначе
// разрешено ровно с начала суток UTC после last_active_on + 60 дней, и подсказка совпадает с границей.
func TestClaimBasisBounds(t *testing.T) {
	last := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	next := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) // 1 окт + 60 дн = 30 нояб → начало 1 дек
	for _, r := range []string{PauseCaptainBanned, PauseCaptainDeleted, PauseCaptainPermitRevoked} {
		if b, at := ClaimBasis(r, last, last); b != ClaimBasisTeamPaused || !at.IsZero() {
			t.Errorf("пауза %s: %q %v", r, b, at)
		}
	}
	// удалённого капитана нет в identity_read_last_active (передача ревью Task 1–3): дня активности нет (нулевое
	// время), основание — пауза captain_deleted, активность не нужна
	if b, _ := ClaimBasis(PauseCaptainDeleted, time.Time{}, last); b != ClaimBasisTeamPaused {
		t.Errorf("удалённый без дня активности: %q", b)
	}
	now := time.Date(2026, 12, 14, 18, 30, 0, 0, time.UTC)
	if b, _ := ClaimBasis(PauseCaptainAway, now.AddDate(0, 0, -61), now); b != ClaimBasisCaptainInactive {
		t.Errorf("пропал 61 день: %q", b)
	}
	if b, _ := ClaimBasis("", now.AddDate(0, 0, -61), now); b != ClaimBasisCaptainInactive {
		t.Errorf("активная, 61 день: %q", b)
	}
	edge := last.Add(InactiveAfter)
	for _, n := range []time.Time{edge, edge.Add(time.Second), edge.Add(23*time.Hour + 59*time.Minute)} {
		b, at := ClaimBasis(PauseCaptainAway, last, n)
		if b != "" || !at.Equal(next) {
			t.Errorf("now %v: %q %v, ждали \"\" %v", n, b, at, next)
		}
	}
	if b, at := ClaimBasis(PauseCaptainAway, last, next); b != ClaimBasisCaptainInactive || !at.Equal(next) {
		t.Errorf("now = available_at: %q %v", b, at)
	}
	// время внутри дня у last_active_on (не полночь) границу не сдвигает
	if _, at := ClaimBasis("", last.Add(17*time.Hour), edge); !at.Equal(next) {
		t.Errorf("last с временем: %v", at)
	}
	// 1000 моментов, рассыпанных по 120 дням квадратичным шагом (детерминированно, без math/rand)
	span := int64(120 * 24 * time.Hour / time.Second)
	for i := range int64(1000) {
		n := last.Add(time.Duration((i*7_919_993+i*i*37)%span) * time.Second)
		b, at := ClaimBasis(PauseCaptainAway, last, n)
		if at.Hour() != 0 || at.Minute() != 0 || at.Second() != 0 || at.Nanosecond() != 0 || at.Location() != time.UTC {
			t.Fatalf("available_at %v — не начало суток UTC", at)
		}
		if !at.Equal(next) {
			t.Fatalf("now %v: available_at %v, ждали %v", n, at, next)
		}
		if allowed := b == ClaimBasisCaptainInactive; allowed != !n.Before(at) {
			t.Fatalf("now %v: basis %q, available_at %v", n, b, at)
		}
	}
}

// TestCaptaincyConstants — сроки спеки §11.1: передача 7 дней, «пропал» — 60.
func TestCaptaincyConstants(t *testing.T) {
	if TransferTTL != 7*24*time.Hour || InactiveAfter != 60*24*time.Hour {
		t.Fatalf("TransferTTL %v, InactiveAfter %v", TransferTTL, InactiveAfter)
	}
}
