// memcap запускает программу с жёстким потолком памяти: `memcap <программа> [аргументы]`.
//
// Ставится в GOFLAGS как -exec, поэтому через него идёт каждый `go test` и `go run`. Бесконечный цикл в тесте 28.12.2026
// занял 17 ГБ за 45 с: -timeout ограничивает только время, GOMEMLIMIT — мягкий и процесс не останавливает. Потолок держит
// job-объект Windows, его наследуют и дочерние процессы. Сверх потолка Go падает с «out of memory».
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	defaultMB = 2048

	extendedLimitInformation = 9
	limitJobMemory           = 0x200
	limitKillOnJobClose      = 0x2000
)

// JOBOBJECT_EXTENDED_LIMIT_INFORMATION для 64-битной Windows.
type extendedLimits struct {
	perProcessUserTime, perJobUserTime int64
	limitFlags                         uint32
	minWorkingSet, maxWorkingSet       uintptr
	activeProcessLimit                 uint32
	affinity                           uintptr
	priorityClass, schedulingClass     uint32
	ioCounters                         [6]uint64
	processMemory, jobMemory           uintptr
	peakProcessMemory, peakJobMemory   uintptr
}

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("использование: memcap <программа> [аргументы]"))
	}
	mb, err := limitMB(os.Getenv("WF_TEST_MEM_MB"))
	if err != nil {
		fail(err)
	}
	// Потолок ставим себе до запуска: ребёнок наследует job с первой инструкции, зазора нет.
	if err := capSelf(mb); err != nil {
		fail(err)
	}
	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fail(err)
	}
}

func limitMB(s string) (int, error) {
	if s == "" {
		return defaultMB, nil
	}
	mb, err := strconv.Atoi(s)
	if err != nil || mb < 64 || mb > 16384 {
		return 0, fmt.Errorf("WF_TEST_MEM_MB=%q: нужно целое от 64 до 16384", s)
	}
	return mb, nil
}

func capSelf(mb int) error {
	k := syscall.NewLazyDLL("kernel32.dll")
	job, _, err := k.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return fmt.Errorf("CreateJobObject: %w", err)
	}
	l := extendedLimits{limitFlags: limitJobMemory | limitKillOnJobClose, jobMemory: uintptr(mb) << 20}
	if ok, _, err := k.NewProc("SetInformationJobObject").Call(job, extendedLimitInformation,
		uintptr(unsafe.Pointer(&l)), unsafe.Sizeof(l)); ok == 0 {
		return fmt.Errorf("SetInformationJobObject: %w", err)
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	if ok, _, err := k.NewProc("AssignProcessToJobObject").Call(job, uintptr(self)); ok == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "memcap:", err)
	os.Exit(125)
}
