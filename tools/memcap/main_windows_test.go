package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Тестовый бинарник сам играет запускаемую программу; прожорливый ребёнок ограничен 1 ГБ и без memcap.
func TestMain(m *testing.M) {
	switch os.Getenv("MEMCAP_CHILD") {
	case "eat":
		var hold [][]byte
		for i := 0; i < 1024; i++ {
			b := make([]byte, 1<<20)
			for j := range b {
				b[j] = 1
			}
			hold = append(hold, b)
		}
		println("съел", len(hold))
		os.Exit(0)
	case "exit7":
		os.Exit(7)
	}
	os.Exit(m.Run())
}

func run(t *testing.T, child, mb string) (string, int) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "memcap.exe")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, os.Args[0])
	cmd.Env = append(os.Environ(), "MEMCAP_CHILD="+child, "WF_TEST_MEM_MB="+mb)
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

func TestKillsOverLimit(t *testing.T) {
	out, code := run(t, "eat", "256")
	if code == 0 || strings.Contains(out, "съел") || !strings.Contains(out, "out of memory") {
		t.Fatalf("потолок 256 МБ не сработал: код %d\n%.600s", code, out)
	}
}

func TestPassesUnderLimit(t *testing.T) {
	if out, code := run(t, "eat", "1536"); code != 0 {
		t.Fatalf("код %d\n%.600s", code, out)
	}
}

func TestKeepsExitCode(t *testing.T) {
	if out, code := run(t, "exit7", ""); code != 7 {
		t.Fatalf("код %d, нужен 7\n%.600s", code, out)
	}
}

func TestRejectsBadLimit(t *testing.T) {
	if out, code := run(t, "exit7", "много"); code != 125 || !strings.Contains(out, "WF_TEST_MEM_MB") {
		t.Fatalf("код %d\n%.600s", code, out)
	}
}
