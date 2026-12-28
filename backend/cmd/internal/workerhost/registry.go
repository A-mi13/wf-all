package workerhost

import (
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	geojobs "wf/backend/internal/geo/jobs"
	"wf/backend/internal/identity"
	identityjobs "wf/backend/internal/identity/jobs"
	identitymail "wf/backend/internal/identity/mail"
	matchesjobs "wf/backend/internal/matches/jobs"
	matchessubs "wf/backend/internal/matches/subscribers"
	mediajobs "wf/backend/internal/media/jobs"
	mediasubs "wf/backend/internal/media/subscribers"
	notifyjobs "wf/backend/internal/notify/jobs"
	notifysubs "wf/backend/internal/notify/subscribers"
	pitchessubs "wf/backend/internal/pitches/subscribers"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/humancheck"
	"wf/backend/internal/platform/idempotency"
	"wf/backend/internal/platform/mail"
	"wf/backend/internal/platform/periodic"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	playersjobs "wf/backend/internal/players/jobs"
	playerssubs "wf/backend/internal/players/subscribers"
	teamsjobs "wf/backend/internal/teams/jobs"
	teamssubs "wf/backend/internal/teams/subscribers"
)

// Subscriptions — подписчики модулей на события: реестр relay и доставки (Run) и переигровки (cmd/worker events
// replay). Каждая спека модуля добавляет сюда свои Subscription (internal/<модуль>/subscribers); log — журнал
// подписчиков (итоги — только числа); ins — клиент River только для вставки (queue.InsertConfig): подписчики matches и
// notify ставят задачи в транзакции доставки, поэтому он создаётся раньше реестра.
func Subscriptions(log *slog.Logger, ins *river.Client[pgx.Tx]) (*events.Registry, error) {
	// удаление аккаунта: media (спека media §3.10), players (спека players §3.8) и teams (спека teams §3.15, часть 1);
	// капитанство teams (план teams 2, R14): аккаунт, допуск и заявка капитана — teams.captaincy;
	// отклонение и снятие фото поля: pitches (спека pitches §3.5)
	return events.NewRegistry(slices.Concat(mediasubs.Subscriptions(mediasubs.Deps{Log: log}),
		playerssubs.Subscriptions(playerssubs.Deps{Log: log}),
		pitchessubs.Subscriptions(pitchessubs.Deps{Log: log}),
		teamssubs.Subscriptions(teamssubs.Deps{Log: log}),
		matchessubs.Subscriptions(matchessubs.Deps{Log: log, Clock: clock.System, River: ins}),
		notifysubs.Subscriptions(notifysubs.Deps{Log: log, Clock: clock.System, River: ins}))...)
}

// mails — виды писем модулей: identity (коды, уведомления безопасности, удаление, сброс 2FA — план I-2, Task 19).
// Composer'ы identity — на кольце WORKER_IDENTITY_SECRET_KEYS (коды из письма) и серверных локалях.
func mails(idd identity.WorkerDeps) (*mail.Registry, error) {
	r := mail.NewRegistry()
	if err := identitymail.Register(r, identitymail.ComposerDeps{Pool: idd.Pool, Secrets: idd.Secrets, Catalog: idd.Catalog,
		Clock: idd.Clock}); err != nil {
		return nil, err
	}
	return r, nil
}

// realWorkers — исполнители воркера; их виды — ровно queue.WorkerKinds (сверка — TestWorkerKinds). idd — зависимости
// задач identity (письма, чистка, анонимизация, сброс 2FA; R7: исполнители identity — только у воркера); md — media
// (обработка, удаление файлов, чистка; хранилище none — задачи файлов отменяются, чистка идёт по строкам); players —
// сверка удалённых, teams — суточная сверка (план teams 2, R23) на пуле pool; matches и notify — видов пока нет, их
// задачи ставит тот же клиент только для вставки, что у identity (idd.River).
func realWorkers(pool *pgxpool.Pool, reg *events.Registry, geo geojobs.Config, log *slog.Logger, sender mail.Sender,
	idd identity.WorkerDeps, md mediajobs.WorkerDeps) (*river.Workers, error) {
	workers := queue.NewWorkers()
	events.AddWorkers(workers, pool, reg)
	river.AddWorker(workers, ratelimit.NewCleanupWorker(pool, clock.System))
	river.AddWorker(workers, humancheck.NewCleanupWorker(pool, clock.System))
	river.AddWorker(workers, idempotency.NewCleanupWorker(pool))
	// вид geo.import регистрируется всегда, и при выключенном импорте: очереди import тогда нет (queues), задача ждёт
	river.AddWorker(workers, geojobs.NewImportWorker(pool, clock.System, geo, log))
	letters, err := mails(idd)
	if err != nil {
		return nil, err
	}
	mail.AddWorkers(workers, letters, sender)
	if err := identityjobs.AddWorkers(workers, idd); err != nil {
		return nil, err
	}
	if err := playersjobs.AddWorkers(workers, playersjobs.WorkerDeps{Pool: pool, Log: log}); err != nil {
		return nil, err
	}
	if err := teamsjobs.AddWorkers(workers, teamsjobs.WorkerDeps{Pool: pool, Log: log, Clock: clock.System}); err != nil {
		return nil, err
	}
	if err := matchesjobs.AddWorkers(workers, matchesjobs.WorkerDeps{Pool: pool, Log: log, Clock: clock.System,
		River: idd.River}); err != nil {
		return nil, err
	}
	if err := notifyjobs.AddWorkers(workers, notifyjobs.WorkerDeps{Pool: pool, Log: log, Clock: clock.System,
		River: idd.River}); err != nil {
		return nil, err
	}
	if err := mediajobs.AddWorkers(workers, md); err != nil {
		return nil, err
	}
	return workers, nil
}

// allWorkers — реестр исполняющего клиента воркера: свои исполнители и заглушки видов admin-api (I1 ревью 10c): став
// лидером River, рескьюер воркера вернёт зависшее письмо staff.mail в retryable, а не выбросит неизвестный вид.
func allWorkers(pool *pgxpool.Pool, reg *events.Registry, geo geojobs.Config, log *slog.Logger, sender mail.Sender,
	idd identity.WorkerDeps, md mediajobs.WorkerDeps) (*river.Workers, error) {
	workers, err := realWorkers(pool, reg, geo, log, sender, idd, md)
	if err != nil {
		return nil, err
	}
	queue.AddForeign(workers, queue.AdminKinds())
	return workers, nil
}

// riverConfig — исполняющий клиент воркера на очередях served (queues): обслуживание — общее с admin-api
// (queue.ClientConfig от queue.MaintenanceConfig, страж TestWorkerRiverMaintenance), периодика — платформа, identity,
// media, players, teams, matches и notify: тот же список у admin-api, лидером River может стать любой (P27, R7; страж
// TestPeriodicSameInBothBinaries).
func riverConfig(served map[string]river.QueueConfig, workers *river.Workers, log *slog.Logger) *river.Config {
	return queue.ClientConfig(served, workers, periodicJobs(), log)
}

// periodicJobs — периодика воркера: платформа, identity, media, players, teams, matches, notify (тот же список у admin-api).
func periodicJobs() []*river.PeriodicJob {
	return slices.Concat(periodic.Jobs(), identityjobs.Periodic(), mediajobs.Periodic(), playersjobs.Periodic(),
		teamsjobs.Periodic(), matchesjobs.Periodic(), notifyjobs.Periodic())
}
