package perm_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/perm"
)

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)

// readActions — действия прав чтения; любое другое действие меняет состояние (Mutating).
var readActions = map[string]bool{"read": true, "search": true}

func action(key string) string { return key[strings.LastIndexByte(key, '.')+1:] }

// Права среза — спека §2.5 дословно: владелец, админ, модератор, поддержка.
var spec25 = []struct{ key, owner, admin, moderator, support string }{
	{"staff.roles.read", "allow", "allow", "allow", "allow"},
	{"staff.accounts.read", "allow", "allow", "deny", "deny"},
	{"staff.roles.grant_elevated", "dual", "deny", "deny", "deny"},
	{"staff.roles.grant", "dual", "dual", "deny", "deny"},
	{"staff.roles.revoke_owner", "dual", "deny", "deny", "deny"},
	{"staff.roles.revoke_admin", "allow", "deny", "deny", "deny"},
	{"staff.roles.revoke", "allow", "allow", "deny", "deny"},
	{"staff.access.reset_elevated", "dual", "deny", "deny", "deny"},
	{"staff.access.reset", "dual", "dual", "deny", "deny"},
	{"staff.invites.resend", "allow", "allow", "deny", "deny"},
	{"staff.sessions.revoke", "allow", "allow", "deny", "deny"},
	{"audit.log.read", "allow", "allow", "scoped", "allow"},
	{"geo.places.search", "allow", "allow", "deny", "deny"},
	{"geo.cities.read", "allow", "allow", "scoped", "allow"},
	{"geo.cities.activate", "allow", "allow", "deny", "deny"},
	{"geo.cities.manage", "allow", "allow", "deny", "deny"},
	{"geo.cities.rename", "allow", "allow", "scoped", "deny"},
	{"geo.districts.manage", "allow", "allow", "scoped", "deny"},
	{"geo.countries.read", "allow", "allow", "allow", "allow"},
	{"geo.countries.manage", "allow", "allow", "deny", "deny"},
	{"geo.countries.rules", "dual", "dual", "deny", "deny"},
	{"geo.imports.read", "allow", "allow", "deny", "allow"},
	{"geo.imports.run", "allow", "allow", "deny", "deny"},
	{"platform.versions.read", "allow", "allow", "allow", "allow"},
	{"platform.versions.manage", "allow", "allow", "deny", "deny"},
	{"platform.flags.read", "allow", "allow", "allow", "allow"},
	{"platform.flags.manage", "allow", "allow", "deny", "deny"},
}

// Права identity — спека identity §7.2 дословно и staff.player_links.manage — §7.6 (план I-1, Task 1):
// ключ, изменение ли, привязка к городу, владелец, админ, модератор, поддержка. Порядок — порядок
// каталога и docs/05 (R8): блок identity сразу после platform, связь сотрудника — последняя в staff.
var specIdentity = []struct {
	key                              string
	mutating, cityBound              bool
	owner, admin, moderator, support string
}{
	{"identity.captain_applications.read", false, true, "allow", "allow", "scoped", "allow"},
	{"identity.captain_applications.decide", true, true, "allow", "allow", "scoped", "deny"},
	{"identity.pii.read", false, true, "allow", "allow", "scoped", "allow"},
	{"identity.mfa.reset", true, false, "dual", "dual", "deny", "deny"},
	{"staff.player_links.manage", true, false, "allow", "deny", "deny", "deny"},
}

// Права players — спека players §7.1 дословно (план players, Task 1): ключ, изменение ли, привязка к городу,
// владелец, админ, модератор, поддержка. Порядок — порядок каталога и docs/05: блок players сразу за identity.
var specPlayers = []struct {
	key                              string
	mutating, cityBound              bool
	owner, admin, moderator, support string
}{
	{"players.profiles.read", false, true, "allow", "allow", "scoped", "allow"},
	{"players.profiles.moderate", true, true, "allow", "allow", "scoped", "deny"},
}

// Права pitches — спека pitches §7.1 дословно (план pitches, Task 1): черновое pitches.pitches.moderate делится на
// публикацию и слияние; комментарии жалоб на фото — отдельное право чтения (Р36). Порядок — порядок каталога и
// docs/05: блок pitches сразу за players.
var specPitches = []struct {
	key                              string
	mutating, cityBound              bool
	owner, admin, moderator, support string
}{
	{"pitches.pitches.read", false, true, "allow", "allow", "scoped", "allow"},
	{"pitches.pitches.moderate", true, true, "allow", "allow", "scoped", "deny"},
	{"pitches.pitches.merge", true, true, "dual", "dual", "deny", "deny"},
	{"pitches.photo_reports.read", false, true, "allow", "allow", "scoped", "deny"},
}

// Права teams — спека teams §7.1 дословно (план teams 1, Task 2, R15): чтение, модерация и решения части 2 (право
// teams.captaincy.decide в каталоге с плана 1 — его объявляют операции части 2). Порядок — порядок каталога и docs/05:
// блок teams сразу за pitches.
var specTeams = []struct {
	key                              string
	mutating, cityBound              bool
	owner, admin, moderator, support string
}{
	{"teams.teams.read", false, true, "allow", "allow", "scoped", "allow"},
	{"teams.teams.moderate", true, true, "allow", "allow", "scoped", "deny"},
	{"teams.captaincy.decide", true, true, "allow", "allow", "scoped", "deny"},
}

// Права matches — спека matches §7 дословно (план matches 1, Task 1а): чтение — и поддержке, отмена — модератору своих
// городов, админу и владельцу. Порядок — порядок каталога и docs/05: блок matches сразу за teams.
var specMatches = []struct {
	key                              string
	mutating, cityBound              bool
	owner, admin, moderator, support string
}{
	{"matches.matches.read", false, true, "allow", "allow", "scoped", "allow"},
	{"matches.matches.moderate", true, true, "allow", "allow", "scoped", "deny"},
}

// ownerOnly — права, которые есть только у владельца (§2.5, §2.6; M5).
var ownerOnly = []string{"staff.roles.grant_elevated", "staff.roles.revoke_owner", "staff.roles.revoke_admin",
	"staff.access.reset_elevated"}

// Ключи по схеме <модуль>.<ресурс>.<действие>, без повторов; описание не ломает таблицу документа;
// Mutating совпадает с действием ключа; Lookup находит каждое право; служебное значение x-permission
// не похоже на ключ каталога.
func TestCatalogKeys(t *testing.T) {
	if len(perm.Catalog) == 0 {
		t.Fatal("каталог пуст")
	}
	seen := map[string]bool{}
	for _, p := range perm.Catalog {
		if !keyRe.MatchString(p.Key) {
			t.Errorf("%q: ключ не <модуль>.<ресурс>.<действие>", p.Key)
		}
		if seen[p.Key] {
			t.Errorf("%q: ключ повторяется", p.Key)
		}
		seen[p.Key] = true
		if strings.TrimSpace(p.Title) == "" || strings.ContainsAny(p.Title, "|`\r\n") {
			t.Errorf("%q: описание %q пустое или ломает таблицу", p.Key, p.Title)
		}
		if p.Mutating == readActions[action(p.Key)] {
			t.Errorf("%q: Mutating=%v не совпадает с действием %q (read/search — чтение)", p.Key, p.Mutating, action(p.Key))
		}
		if got, ok := perm.Lookup(p.Key); !ok || got != p {
			t.Errorf("Lookup(%q) = %+v, %v", p.Key, got, ok)
		}
	}
	if _, ok := perm.Lookup("staff.roles.nope"); ok {
		t.Error("Lookup нашёл несуществующее право")
	}
	if !slices.Equal(perm.Service, []string{perm.Anonymous, perm.Session, perm.Self, perm.Handler}) {
		t.Errorf("служебные значения: %v", perm.Service)
	}
	for _, s := range perm.Service {
		if keyRe.MatchString(s) || seen[s] {
			t.Errorf("служебное значение %q совпадает по форме с ключом каталога", s)
		}
	}
}

// Матрица полная: у каждого права значение для каждой роли и только известные значения.
func TestMatrixComplete(t *testing.T) {
	if !slices.Equal(perm.Roles, []perm.Role{perm.Owner, perm.Admin, perm.Moderator, perm.Support}) {
		t.Fatalf("роли: %v", perm.Roles)
	}
	if len(perm.Matrix) != len(perm.Catalog) {
		t.Errorf("в матрице %d строк, в каталоге %d", len(perm.Matrix), len(perm.Catalog))
	}
	for _, p := range perm.Catalog {
		values, ok := perm.Matrix[p.Key]
		if !ok {
			t.Errorf("%s: нет строки матрицы", p.Key)
			continue
		}
		if len(values) != len(perm.Roles) {
			t.Errorf("%s: значений %d, ролей %d", p.Key, len(values), len(perm.Roles))
		}
		for _, r := range perm.Roles {
			g, ok := values[r]
			if !ok || g > auth.GrantDual {
				t.Errorf("%s: роль %s — значение %d (есть: %v)", p.Key, r, g, ok)
			}
		}
	}
}

// Права среза совпадают со спекой §2.5 и не черновые; в обе стороны: нечерновое право вне §2.5 —
// правка матрицы мимо спеки.
func TestMatrixMatchesSpec(t *testing.T) {
	inSpec := map[string]bool{}
	for _, s := range spec25 {
		inSpec[s.key] = true
	}
	for _, s := range specIdentity {
		inSpec[s.key] = true
	}
	for _, s := range specPlayers {
		inSpec[s.key] = true
	}
	for _, s := range specPitches {
		inSpec[s.key] = true
	}
	for _, s := range specTeams {
		inSpec[s.key] = true
	}
	for _, s := range specMatches {
		inSpec[s.key] = true
	}
	for _, p := range perm.Catalog {
		if !p.Draft && !inSpec[p.Key] {
			t.Errorf("%s: нечерновое право, которого нет в спеке §2.5 (и в spec25)", p.Key)
		}
	}
	for _, s := range spec25 {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
	}
}

// Права identity и связь сотрудника с учёткой игрока (спека identity §7.2, §7.6; план I-1, Task 1, R8):
// рабочие (не черновые), вид, привязка к городу и значения по ролям — по таблице; блок identity идёт сразу
// за platform, staff.player_links.manage — последняя строка блока staff; черновое teams.captains.approve
// удалено (К7), identity.pii.read перестало быть черновым.
func TestCatalogIdentityRows(t *testing.T) {
	index := map[string]int{}
	for i, p := range perm.Catalog {
		index[p.Key] = i
	}
	for _, s := range specIdentity {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		if p.Mutating != s.mutating || p.CityBound != s.cityBound {
			t.Errorf("%s: Mutating=%v CityBound=%v, по спеке %v %v", s.key, p.Mutating, p.CityBound, s.mutating, s.cityBound)
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
	}
	if _, ok := perm.Lookup("teams.captains.approve"); ok {
		t.Error("teams.captains.approve: черновое право удалено спекой identity (К7), а оно в каталоге")
	}
	// порядок блоков (R8): identity сразу за последней строкой platform, по порядку таблицы
	last := index["platform.flags.manage"]
	for i, s := range specIdentity[:4] {
		if index[s.key] != last+1+i {
			t.Errorf("%s: строка %d, ждали %d (блок identity сразу за platform)", s.key, index[s.key], last+1+i)
		}
	}
	links, ok := index["staff.player_links.manage"]
	if !ok || links == 0 || links+1 >= len(perm.Catalog) {
		t.Fatal("staff.player_links.manage: нет в каталоге или стоит с краю")
	}
	if prev, next := perm.Catalog[links-1].Key, perm.Catalog[links+1].Key; prev != "staff.sessions.revoke" ||
		strings.HasPrefix(next, "staff.") {
		t.Errorf("staff.player_links.manage: соседи %s и %s — ждали последней строкой блока staff", prev, next)
	}
}

// Права players (спека players §7.1; план players, Task 1): рабочие, вид, привязка к городу и значения по ролям — по
// таблице; блок players идёт сразу за последней строкой identity (identity.mfa.reset), по порядку таблицы.
func TestCatalogPlayersRows(t *testing.T) {
	index := map[string]int{}
	for i, p := range perm.Catalog {
		index[p.Key] = i
	}
	last, ok := index["identity.mfa.reset"]
	if !ok {
		t.Fatal("identity.mfa.reset: нет в каталоге — порядок блока players проверить не с чем")
	}
	for i, s := range specPlayers {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		if p.Mutating != s.mutating || p.CityBound != s.cityBound {
			t.Errorf("%s: Mutating=%v CityBound=%v, по спеке %v %v", s.key, p.Mutating, p.CityBound, s.mutating, s.cityBound)
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
		if index[s.key] != last+1+i {
			t.Errorf("%s: строка %d, ждали %d (блок players сразу за identity)", s.key, index[s.key], last+1+i)
		}
	}
}

// Права pitches (спека pitches §7.1; план pitches, Task 1): рабочие, вид, привязка к городу и значения по ролям — по
// таблице; блок pitches идёт сразу за последней строкой players (players.profiles.moderate), по порядку таблицы.
func TestCatalogPitchesRows(t *testing.T) {
	index := map[string]int{}
	for i, p := range perm.Catalog {
		index[p.Key] = i
	}
	last, ok := index["players.profiles.moderate"]
	if !ok {
		t.Fatal("players.profiles.moderate: нет в каталоге — порядок блока pitches проверить не с чем")
	}
	for i, s := range specPitches {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		if p.Mutating != s.mutating || p.CityBound != s.cityBound {
			t.Errorf("%s: Mutating=%v CityBound=%v, по спеке %v %v", s.key, p.Mutating, p.CityBound, s.mutating, s.cityBound)
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
		if index[s.key] != last+1+i {
			t.Errorf("%s: строка %d, ждали %d (блок pitches сразу за players)", s.key, index[s.key], last+1+i)
		}
	}
}

// Права teams (спека teams §7.1; план teams 1, Task 2, R15): рабочие, вид, привязка к городу и значения по ролям — по
// таблице; блок teams идёт сразу за последней строкой pitches (pitches.photo_reports.read), по порядку таблицы.
func TestCatalogTeamsRows(t *testing.T) {
	index := map[string]int{}
	for i, p := range perm.Catalog {
		index[p.Key] = i
	}
	last, ok := index["pitches.photo_reports.read"]
	if !ok {
		t.Fatal("pitches.photo_reports.read: нет в каталоге — порядок блока teams проверить не с чем")
	}
	for i, s := range specTeams {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		if p.Mutating != s.mutating || p.CityBound != s.cityBound {
			t.Errorf("%s: Mutating=%v CityBound=%v, по спеке %v %v", s.key, p.Mutating, p.CityBound, s.mutating, s.cityBound)
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
		if index[s.key] != last+1+i {
			t.Errorf("%s: строка %d, ждали %d (блок teams сразу за pitches)", s.key, index[s.key], last+1+i)
		}
	}
}

// Права matches (спека matches §7; план matches 1, Task 1а): рабочие, вид, привязка к городу и значения по ролям — по
// таблице; блок matches идёт сразу за последней строкой teams (teams.captaincy.decide), по порядку таблицы.
func TestCatalogMatchesRows(t *testing.T) {
	index := map[string]int{}
	for i, p := range perm.Catalog {
		index[p.Key] = i
	}
	last, ok := index["teams.captaincy.decide"]
	if !ok {
		t.Fatal("teams.captaincy.decide: нет в каталоге — порядок блока matches проверить не с чем")
	}
	for i, s := range specMatches {
		p, ok := perm.Lookup(s.key)
		if !ok || p.Draft {
			t.Errorf("%s: права нет в каталоге или оно черновое", s.key)
			continue
		}
		if p.Mutating != s.mutating || p.CityBound != s.cityBound {
			t.Errorf("%s: Mutating=%v CityBound=%v, по спеке %v %v", s.key, p.Mutating, p.CityBound, s.mutating, s.cityBound)
		}
		m := perm.Matrix[s.key]
		got := [4]string{m[perm.Owner].String(), m[perm.Admin].String(), m[perm.Moderator].String(), m[perm.Support].String()}
		if want := [4]string{s.owner, s.admin, s.moderator, s.support}; got != want {
			t.Errorf("%s: %v, по спеке %v", s.key, got, want)
		}
		if index[s.key] != last+1+i {
			t.Errorf("%s: строка %d, ждали %d (блок matches сразу за teams)", s.key, index[s.key], last+1+i)
		}
	}
}

// Инварианты ролевой модели (docs/05, M5).
func TestMatrixInvariants(t *testing.T) {
	for _, p := range perm.Catalog {
		m := perm.Matrix[p.Key]
		if m[perm.Owner] == auth.GrantDeny {
			t.Errorf("%s: у владельца deny — владелец может всё", p.Key)
		}
		for _, r := range perm.Roles {
			if m[r] == auth.GrantScoped && r != perm.Moderator {
				t.Errorf("%s: scoped у роли %s — города бывают только у модератора", p.Key, r)
			}
			if m[r] == auth.GrantDual && !p.Mutating {
				t.Errorf("%s: dual у права чтения", p.Key)
			}
		}
		if p.Mutating && m[perm.Support] != auth.GrantDeny {
			t.Errorf("%s: поддержка только читает, а здесь %s", p.Key, m[perm.Support])
		}
		if p.Mutating && m[perm.Moderator] != auth.GrantScoped && m[perm.Moderator] != auth.GrantDeny {
			t.Errorf("%s: модератор меняет только в своих городах, а здесь %s", p.Key, m[perm.Moderator])
		}
	}
	for _, key := range ownerOnly {
		if _, ok := perm.Lookup(key); !ok {
			t.Errorf("%s: права нет — инвариант проверяет вхолостую", key)
			continue
		}
		for _, r := range []perm.Role{perm.Admin, perm.Moderator, perm.Support} {
			if g := perm.Matrix[key][r]; g != auth.GrantDeny {
				t.Errorf("%s: у роли %s значение %s — право только владельца", key, r, g)
			}
		}
	}
}

// strength — сила значения для сравнения ролей: allow (сам, везде) > scoped (сам, в своих городах) >
// dual (только вдвоём) > deny.
func strength(g auth.Grant) int {
	switch g {
	case auth.GrantAllow:
		return 3
	case auth.GrantScoped:
		return 2
	case auth.GrantDual:
		return 1
	default:
		return 0
	}
}

// Иерархия ролей (R1, M3): у владельца ни в одной строке не строже, чем у админа (нет owner=dual при
// admin=allow); админ не слабее модератора и поддержки; scoped — только у прав, привязанных к городу;
// права audit.* — только чтение (удалить или править журнал не может никто).
func TestMatrixHierarchy(t *testing.T) {
	cityBound := 0
	for _, p := range perm.Catalog {
		m := perm.Matrix[p.Key]
		if strength(m[perm.Owner]) < strength(m[perm.Admin]) {
			t.Errorf("%s: у владельца %s строже, чем у админа %s", p.Key, m[perm.Owner], m[perm.Admin])
		}
		for _, r := range []perm.Role{perm.Moderator, perm.Support} {
			if strength(m[perm.Admin]) < strength(m[r]) {
				t.Errorf("%s: админ (%s) слабее роли %s (%s)", p.Key, m[perm.Admin], r, m[r])
			}
		}
		if p.CityBound {
			cityBound++
		}
		for _, r := range perm.Roles {
			if m[r] == auth.GrantScoped && !p.CityBound {
				t.Errorf("%s: scoped у права без привязки к городу — городам модератора не с чем сверяться", p.Key)
			}
		}
		if strings.HasPrefix(p.Key, "audit.") && p.Mutating {
			t.Errorf("%s: право изменения журнала действий — журнал только читают", p.Key)
		}
	}
	if cityBound == 0 {
		t.Fatal("нет прав с привязкой к городу — проверка scoped вхолостую")
	}
	if p, ok := perm.Lookup("audit.log.read"); !ok || p.Mutating {
		t.Fatal("audit.log.read: права нет или оно не чтение — проверка audit.* вхолостую")
	}
}

// Права с привязкой к городу перечислены явно: значение scoped у них осмысленно.
func TestCityBound(t *testing.T) {
	want := []string{"audit.log.read", "geo.cities.read", "geo.cities.manage", "geo.cities.rename",
		"geo.districts.manage", "identity.captain_applications.read", "identity.captain_applications.decide",
		"identity.pii.read", "players.profiles.read", "players.profiles.moderate", "pitches.pitches.read",
		"pitches.pitches.moderate", "pitches.pitches.merge", "pitches.photo_reports.read", "teams.teams.read",
		"teams.teams.moderate", "teams.captaincy.decide", "matches.matches.read", "matches.matches.moderate",
		"moderation.reports.read", "moderation.reports.resolve",
		"moderation.restrictions.apply", "results.reports.annul"}
	var got []string
	for _, p := range perm.Catalog {
		if p.CityBound {
			got = append(got, p.Key)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("права с привязкой к городу:\n%v\nнужно:\n%v", got, want)
	}
}

// Права роли: без черновых строк и без deny, значения — из матрицы, отдаётся копия (P12).
func TestGrants(t *testing.T) {
	drafts := 0
	for _, p := range perm.Catalog {
		if p.Draft {
			drafts++
		}
	}
	if drafts == 0 {
		t.Fatal("в каталоге нет черновых строк — проверка «без Draft» вхолостую")
	}
	for _, r := range perm.Roles {
		g := perm.Grants(r)
		for key, v := range g {
			p, ok := perm.Lookup(key)
			if !ok || p.Draft {
				t.Errorf("%s: %s — неизвестное или черновое право в правах роли", r, key)
			}
			if v == auth.GrantDeny || v != perm.Matrix[key][r] {
				t.Errorf("%s: %s = %s, в матрице %s", r, key, v, perm.Matrix[key][r])
			}
		}
		for _, p := range perm.Catalog {
			if _, ok := g[p.Key]; !ok && !p.Draft && perm.Matrix[p.Key][r] != auth.GrantDeny {
				t.Errorf("%s: право %s пропущено", r, p.Key)
			}
		}
	}
	g := perm.Grants(perm.Support)
	g["staff.roles.grant_elevated"] = auth.GrantAllow
	if _, ok := perm.Grants(perm.Support)["staff.roles.grant_elevated"]; ok {
		t.Fatal("Grants отдаёт общую карту: правка вызывающего изменила права роли")
	}
	if n := len(perm.Grants(perm.Role("intern"))); n != 0 {
		t.Fatalf("незнакомая роль получила %d прав", n)
	}
}
