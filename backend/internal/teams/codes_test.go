package teams

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Страж (образец — pitches/codes_test.go): каждая экспортированная константа Code… пакета teams (любого нетестового
// файла) входит хотя бы в один список — PublicCodes или AdminCodes. Иначе код ушёл бы клиенту без строки x-error-codes
// и текста: TestTeamsPublicCodesDocumented (internal/httpapi/public) и TestTeamsAdminCodesDocumented
// (internal/httpapi/admin) сверяют контракты только со списками. Обратное направление (список → контракт) — у них.
func TestCodeConstantsListed(t *testing.T) {
	t.Parallel()
	consts := packageCodeConstants(t, ".")
	if len(consts) < len(PublicCodes) {
		t.Fatalf("в пакете найдено %d констант Code… — страж проверяет вхолостую", len(consts))
	}
	if bad := unlisted(consts); len(bad) != 0 {
		t.Fatalf("константы кодов вне PublicCodes и AdminCodes: %v", bad)
	}
}

// Подсадка бага: лишняя экспортированная константа кода без списка ловится (в том числе из другого файла пакета);
// константа из списка, неэкспортированная, не Code… и константа тестового файла — нет.
func TestCodeConstantsListedCatchesStray(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"codes.go": "package teams\nconst (\n\tCodeNotFound = \"teams.not_found\"\n\tcodeLocal = \"teams.local\"\n" +
			"\tMaxThing = \"x\"\n)\n",
		"other.go":  "package teams\nconst CodeStray = \"teams.stray\"\n",
		"x_test.go": "package teams\nconst CodeTestOnly = \"teams.test_only\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := unlisted(packageCodeConstants(t, dir)); !slices.Equal(got, []string{"CodeStray = teams.stray"}) {
		t.Fatalf("подсадка: %v", got)
	}
}

// Коды модуля — с префиксом teams. (общие коды платформы и identity.restricted — не константы модуля).
func TestCodesPrefixed(t *testing.T) {
	t.Parallel()
	for _, c := range slices.Concat(PublicCodes, AdminCodes) {
		if !strings.HasPrefix(c, "teams.") {
			t.Errorf("%s: код teams без префикса teams.", c)
		}
	}
}

// Списки — ровно спека teams §6.4 (public — части 1 и 2 и teams.consent_outdated, R6) и §7.2 (admin, U5; часть 2 —
// решения по запросам «капитан пропал»): код вне списка не попадёт в контракт, лишний — в контракт без сценария.
// Сверку с контрактами держат стражи internal/httpapi/{public,admin}.
func TestCodeListsMatchSpec(t *testing.T) {
	t.Parallel()
	public := []string{"teams.already_member", "teams.captain_cannot_leave", "teams.captain_elsewhere_in_city",
		"teams.choice_unavailable", "teams.city_change_needs_choices", "teams.claim_exists", "teams.claim_not_allowed",
		"teams.consent_outdated", "teams.feature_disabled", "teams.forbidden_role", "teams.handover_ineligible",
		"teams.invite_cooldown", "teams.invite_invalid", "teams.join_ineligible", "teams.name_taken", "teams.not_found",
		"teams.player_not_found", "teams.rename_too_soon", "teams.request_closed", "teams.request_cooldown",
		"teams.roster_full", "teams.roster_limit_invalid", "teams.shirt_number_taken", "teams.team_not_active",
		"teams.thresholds_too_soon", "teams.transfer_closed", "teams.transfer_exists", "teams.version_conflict"}
	admin := []string{"teams.name_taken", "teams.not_found", "teams.request_closed", "teams.self_action",
		"teams.transfer_exists", "teams.version_conflict"}
	if got := slices.Sorted(slices.Values(PublicCodes)); !slices.Equal(got, public) {
		t.Errorf("PublicCodes %v, по спеке §6.4 %v", got, public)
	}
	if got := slices.Sorted(slices.Values(AdminCodes)); !slices.Equal(got, admin) {
		t.Errorf("AdminCodes %v, по §7.2 %v", got, admin)
	}
}

// packageCodeConstants — экспортированные строковые константы Code… всех файлов пакета в dir (без _test.go): имя →
// значение.
func packageCodeConstants(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		maps.Copy(out, codeConstants(t, filepath.Join(dir, name)))
	}
	return out
}

// codeConstants — экспортированные строковые константы Code… файла: имя → значение.
func codeConstants(t *testing.T, name string) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if !id.IsExported() || !strings.HasPrefix(id.Name, "Code") || len(id.Name) < 5 || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s: значение — не строковый литерал", id.Name)
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out[id.Name] = v
			}
		}
	}
	return out
}

// unlisted — «имя = значение» констант, которых нет ни в одном из списков, по алфавиту.
func unlisted(consts map[string]string) []string {
	var bad []string
	for name, v := range consts {
		if !slices.Contains(PublicCodes, v) && !slices.Contains(AdminCodes, v) {
			bad = append(bad, name+" = "+v)
		}
	}
	slices.Sort(bad)
	return bad
}
