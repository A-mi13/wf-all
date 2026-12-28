package jobs

import "github.com/riverqueue/river"

// Periodic — периодика matches; пока пусто. Подключают оба бинарника, которые могут стать лидером River
// (cmd/internal/workerhost и cmd/admin-api, страж TestPeriodicSameInBothBinaries); исполняет воркер.
func Periodic() []*river.PeriodicJob { return nil }
