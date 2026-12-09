package pitches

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

// Страж (образец — identity/codes_test.go): каждая экспортированная константа Code… пакета pitches (любого
// нетестового файла) входит хотя бы в один список — PublicCodes или AdminCodes. Иначе код ушёл бы клиенту без строки
// x-error-codes и текста: TestPitchesPublicCodesDocumented (internal/httpapi/public) и TestPitchesAdminCodesDocumented
// (internal/httpapi/admin) сверяют контракты только со списками. Обратное направление (список → контракт) — у них.
func TestCodeConstantsListed(t *testing.T) {
	t.Parallel()
	consts := packageCodeConstants(t, ".")
	if len(consts) < len(AdminCodes) {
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
		"codes.go": "package pitches\nconst (\n\tCodeNotFound = \"pitches.not_found\"\n\tcodeLocal = \"pitches.local\"\n" +
			"\tMaxThing = \"x\"\n)\n",
		"other.go":  "package pitches\nconst CodeStray = \"pitches.stray\"\n",
		"x_test.go": "package pitches\nconst CodeTestOnly = \"pitches.test_only\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := unlisted(packageCodeConstants(t, dir)); !slices.Equal(got, []string{"CodeStray = pitches.stray"}) {
		t.Fatalf("подсадка: %v", got)
	}
}

// Коды модуля — с префиксом pitches. (общие коды платформы вроде validation.failed — не константы модуля).
func TestCodesPrefixed(t *testing.T) {
	t.Parallel()
	for _, c := range slices.Concat(PublicCodes, AdminCodes) {
		if !strings.HasPrefix(c, "pitches.") {
			t.Errorf("%s: код pitches без префикса pitches.", c)
		}
	}
}

// Списки — ровно спека pitches §6.4 (public, 14 кодов) и решение плана R10 (admin): код вне списка не попадёт в
// контракт, лишний — в контракт без сценария. Сверку с контрактами держат стражи internal/httpapi/{public,admin}.
func TestCodeListsMatchSpec(t *testing.T) {
	t.Parallel()
	public := []string{"pitches.city_not_found", "pitches.district_not_found", "pitches.edit_pending_exists",
		"pitches.not_captain", "pitches.not_found", "pitches.not_pending", "pitches.not_published",
		"pitches.nothing_to_change", "pitches.photo_limit", "pitches.photo_not_found", "pitches.proposal_closed",
		"pitches.proposal_not_found", "pitches.too_far_from_city", "pitches.too_many_pending"}
	admin := []string{"pitches.confirm_mismatch", "pitches.district_not_found", "pitches.invalid_transition",
		"pitches.merge_invalid", "pitches.not_found", "pitches.nothing_to_change", "pitches.photo_not_found",
		"pitches.proposal_closed", "pitches.proposal_not_found", "pitches.self_action", "pitches.too_far_from_city",
		"pitches.version_conflict"}
	if got := slices.Sorted(slices.Values(PublicCodes)); !slices.Equal(got, public) {
		t.Errorf("PublicCodes %v, по спеке §6.4 %v", got, public)
	}
	if got := slices.Sorted(slices.Values(AdminCodes)); !slices.Equal(got, admin) {
		t.Errorf("AdminCodes %v, по R10 %v", got, admin)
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
