package players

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

// Страж (образец — identity/codes_test.go): каждая экспортированная константа Code… пакета players (любого
// нетестового файла) входит хотя бы в один список — PublicCodes или AdminCodes. Иначе код ушёл бы клиенту без строки
// x-error-codes и текста: TestPlayersPublicCodesDocumented (internal/httpapi/public) и TestPlayersAdminCodesDocumented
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
		"codes.go": "package players\nconst (\n\tCodeNotFound = \"players.not_found\"\n\tcodeLocal = \"players.local\"\n" +
			"\tMaxThing = \"x\"\n)\n",
		"other.go":  "package players\nconst CodeStray = \"players.stray\"\n",
		"x_test.go": "package players\nconst CodeTestOnly = \"players.test_only\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := unlisted(packageCodeConstants(t, dir)); !slices.Equal(got, []string{"CodeStray = players.stray"}) {
		t.Fatalf("подсадка: %v", got)
	}
}

// Коды модуля — с префиксом players. (общие коды платформы вроде validation.failed — не константы модуля).
func TestCodesPrefixed(t *testing.T) {
	t.Parallel()
	for _, c := range slices.Concat(PublicCodes, AdminCodes) {
		if !strings.HasPrefix(c, "players.") {
			t.Errorf("%s: код players без префикса players.", c)
		}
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
