package matches

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Страж (образец — teams/codes_test.go): каждая экспортированная константа Code… пакета (любого нетестового файла) входит
// хотя бы в один список — PublicCodes или AdminCodes. Иначе код ушёл бы клиенту без строки x-error-codes и текста:
// TestMatchesPublicCodesDocumented и TestMatchesAdminCodesDocumented сверяют контракты только со списками.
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

// Проба: лишняя экспортированная константа кода ловится и из другого файла пакета; неэкспортированная, не Code… и из
// тестового файла — нет.
func TestCodeConstantsListedCatchesStray(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"codes.go": "package matches\nconst (\n\tCodeNotFound = \"matches.not_found\"\n\tcodeLocal = \"matches.local\"\n" +
			"\tMaxThing = \"x\"\n)\n",
		"other.go":  "package matches\nconst CodeStray = \"matches.stray\"\n",
		"x_test.go": "package matches\nconst CodeTestOnly = \"matches.test_only\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := unlisted(packageCodeConstants(t, dir)); !slices.Equal(got, []string{"CodeStray = matches.stray"}) {
		t.Fatalf("подсадка: %v", got)
	}
}

// Списки — ровно спека matches §6.3 (public) и §7 с R21 (admin). Контракты с ними сверяют internal/httpapi/{public,admin}.
func TestCodeListsMatchSpec(t *testing.T) {
	t.Parallel()
	public := []string{"matches.age_not_allowed", "matches.challenge_closed", "matches.exit_limit", "matches.forbidden",
		"matches.forbidden_role", "matches.invite_closed", "matches.limit_reached", "matches.minor_locked", "matches.not_found",
		"matches.not_open", "matches.offer_expired", "matches.opponent_not_allowed", "matches.pitch_busy",
		"matches.pitch_unavailable", "matches.player_not_found", "matches.rejected", "matches.removed", "matches.slot_taken",
		"matches.team_unavailable", "matches.thresholds_too_soon", "matches.too_late", "matches.try_again",
		"matches.version_conflict"}
	admin := []string{"matches.not_found", "matches.not_open", "matches.self_action", "matches.try_again",
		"matches.version_conflict"}
	if got := slices.Sorted(slices.Values(PublicCodes)); !slices.Equal(got, public) {
		t.Errorf("PublicCodes %v, по спеке §6.3 %v", got, public)
	}
	if got := slices.Sorted(slices.Values(AdminCodes)); !slices.Equal(got, admin) {
		t.Errorf("AdminCodes %v, по §7 %v", got, admin)
	}
}

// Ограничение аккаунта — чужой код и 403, а не код модуля.
func TestErrRestricted(t *testing.T) {
	t.Parallel()
	if p := ErrRestricted.Problem(); p.Status != http.StatusForbidden || p.Code != "identity.restricted" {
		t.Fatalf("%+v", p)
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
