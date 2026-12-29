package app

import (
	"runtime"
	"slices"
	"testing"
	"time"
)

// sameCost — медианы 50 вызовов двух веток расходятся меньше чем на 15 % (§9.1). Измеряет ветки, а не порядок вызовов:
// в строгом чередовании «a, b, a, b» всё, что случается через раз, достаётся одной и той же ветке — сборка мусора
// (argon2 берёт 19 МиБ на вызов), уведомление River (не чаще раза в короткий интервал). CI 29.12 дважды показал
// 16 % у первой в паре, хотя запросы к базе у веток одни и те же (TestCodeDecoySameWork). Поэтому порядок в парах
// меняется (a, b, b, a), а куча перед замером — убрана.
func sameCost(t *testing.T, nameA string, a func(), nameB string, b func()) {
	t.Helper()
	timed := func(f func()) time.Duration {
		runtime.GC()
		start := time.Now()
		f()
		return time.Since(start)
	}
	var as, bs []time.Duration
	for i := range 50 {
		if i%2 == 0 {
			as = append(as, timed(a))
			bs = append(bs, timed(b))
		} else {
			bs = append(bs, timed(b))
			as = append(as, timed(a))
		}
	}
	median := func(ds []time.Duration) time.Duration {
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	ma, mb := median(as), median(bs)
	diff := (ma - mb).Abs().Seconds() / max(ma, mb).Seconds()
	t.Logf("медианы: %s %v, %s %v — расхождение %.0f%%", nameA, ma, nameB, mb, diff*100)
	if diff >= 0.15 {
		t.Fatal("ветки отличаются по времени на 15 % и больше")
	}
}
