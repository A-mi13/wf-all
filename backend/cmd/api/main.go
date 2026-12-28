// Command api — публичный HTTP API для веба и приложений. Ничего админского сюда не линкуется.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/cmd/internal/workerhost"
	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/identity"
	identityhttp "wf/backend/internal/identity/httpapi"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/pitches"
	pitcheshttp "wf/backend/internal/pitches/httpapi"
	"wf/backend/internal/platform/appversion"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/config"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/humancheck"
	"wf/backend/internal/platform/ipgeo"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/platform/logx"
	"wf/backend/internal/platform/password"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/risk"
	"wf/backend/internal/platform/server"
	"wf/backend/internal/platform/token"
	"wf/backend/internal/players"
	playershttp "wf/backend/internal/players/httpapi"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := dispatch(ctx, os.Args[1:], os.Environ(), os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(exitCode(err))
	}
}

func run(ctx context.Context, environ []string, logOut io.Writer) error {
	cfg, err := config.Load[config.API]("API_", environ)
	if err != nil {
		return err
	}
	// ключи, лимиты и доверие к заголовкам проверяются до подключения к базе
	jwtKeys, err := token.ParseKeys(cfg.Auth.JWTSeeds)
	if err != nil {
		return err
	}
	if _, err := humancheck.ParseKeys(cfg.Humancheck.Keys); err != nil {
		return err
	}
	rules, err := ratelimit.ParseRules(cfg.RateLimits, ratelimit.DefaultRules())
	if err != nil {
		return err
	}
	if err := rules.Validate(); err != nil {
		return err
	}
	// identity: кольца, документы и база города по IP — до базы: битое значение — отказ старта
	secrets, err := keys.NewRing(cfg.Identity.SecretKeys)
	if err != nil {
		return fmt.Errorf("API_IDENTITY_SECRET_KEYS: %w", err)
	}
	devices, err := keys.NewRing(cfg.Identity.DeviceKeys)
	if err != nil {
		return fmt.Errorf("API_IDENTITY_DEVICE_KEYS: %w", err)
	}
	legal, err := identity.ParseLegalDocuments(cfg.LegalDocuments)
	if err != nil {
		return err
	}
	// players: текст согласия и origin веба — до базы (спека players §11.2): битое значение — отказ старта
	consent, err := players.ParseConsent(cfg.Players.Consent)
	if err != nil {
		return err
	}
	webOrigin, err := players.ParseWebOrigin(cfg.Players.WebOrigin)
	if err != nil {
		return err
	}
	// teams: кольцо кодов ссылок и текст согласия капитана — до базы (спека teams §11.1a, R6, R18): битое — отказ старта
	inviteKeys, err := keys.NewRing(cfg.Teams.InviteKeys)
	if err != nil {
		return fmt.Errorf("API_TEAMS_INVITE_KEYS: %w", err)
	}
	captainConsent, err := teams.ParseConsent(cfg.Teams.CaptainConsent)
	if err != nil {
		return err
	}
	// /.well-known до веба (К4): битый API_WELLKNOWN_ANDROID — отказ старта здесь, до базы
	wellKnown, err := identityhttp.WellKnown(cfg.WellKnown.AppleAppIDs, cfg.WellKnown.Android)
	if err != nil {
		return err
	}
	pc := peer.Config{TrustedProxies: cfg.Peer.TrustedProxies, BFFNets: cfg.Peer.BFFNets, BFFSecrets: cfg.Peer.BFFSecrets,
		ClientIPHeader: cfg.Peer.ClientIPHeader}
	if err := pc.Validate(); err != nil {
		return err
	}
	loc, closeGeo, err := ipgeo.Open(cfg.IPGeoDB)
	if err != nil {
		return err
	}
	// закрывается после возврата RunHTTP/RunService — HTTP уже дренирован, фон остановлен: запрос в полёте не читает
	// закрытый mmap (иначе SIGSEGV maxminddb)
	defer func() { _ = closeGeo.Close() }()
	// хранилище и цели media — до базы: fs в прод-образе, негодные ключи или цель — отказ старта
	blobs, purposes, err := openBlob(ctx, environ, clock.System)
	if err != nil {
		return err
	}
	hc := server.HTTPConfig{Log: cfg.Log, HTTP: cfg.HTTP, DB: cfg.DB}
	build := func(log *slog.Logger, pool *pgxpool.Pool) (http.Handler, error) {
		// PoW — проверка решения по риску в сценариях identity (humancheck.Require)
		pow, err := humancheck.NewPoW(pool, clock.System, humancheck.PoWConfig{
			Keys: cfg.Humancheck.Keys, TTL: cfg.Humancheck.TTL, MaxNumber: cfg.Humancheck.MaxNumber,
		})
		if err != nil {
			return nil, err
		}
		tokens := token.NewIssuer(jwtKeys, clock.System)
		limiter := ratelimit.NewPG(pool, clock.System, ratelimit.Players)
		// один справочник городов на сборку: geo-ручки, identity, карточки players, поля pitches и команды teams
		g := geo.New(pool)
		// клиент River только для вставки (письма identity в транзакции действия): один у identity и у её операций в
		// транзакциях teams
		ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
		if err != nil {
			return nil, err
		}
		idh, err := buildIdentity(log, pool, identity.Deps{Clock: clock.System, Secrets: secrets, Devices: devices,
			Limiter: limiter, LimiterTx: func(tx pgx.Tx) ratelimit.Limiter { return ratelimit.NewPG(tx, clock.System, ratelimit.Players) },
			Human: pow, Geo: g, Flags: flags.NewStore(pool), IPGeo: loc, Legal: legal,
			Tokens: tokens, TOTPIssuer: cfg.Identity.TOTPIssuer, CaptainChecks: captainChecks(), River: ins})
		if err != nil {
			return nil, err
		}
		th, err := newTeams(log, pool, clock.System, g, captainConsent, webOrigin, inviteKeys, ins, idh)
		if err != nil {
			return nil, err
		}
		mk, err := newMedia(log, pool, blobs, purposes, clock.System, limiter, rules)
		if err != nil {
			return nil, err
		}
		return public.NewHandler(log, public.Options{
			Docs:           cfg.HTTP.DocsEnabled,
			RequestTimeout: cfg.HTTP.RequestTimeout,
			Peer:           pc,
			DB:             pool,
			Tokens:         tokens,
			Identity:       idh,
			Players:        newPlayers(pool, clock.System, g, consent, webOrigin),
			Pitches:        newPitches(pool, clock.System, g, mk),
			Teams:          th,
			WellKnown:      wellKnown,
			// загрузчик identity (статус, отзыв, сроки, ограничения, допуски) под кэшем 5 с: отзыв действует ≤ 5 с
			Sessions:    auth.NewCachedLoader(identity.NewSessionLoader(pool, clock.System), 5*time.Second, clock.System, 100_000),
			Limiter:     limiter,
			RateRules:   rules,
			Geo:         g,
			AppVersions: appversion.NewReader(pool),
			Media:       mk.devMedia(log),
			E2E:         mediaE2E(mk, pool, log),
		})
	}
	if !cfg.EmbedWorker {
		// прод: фон — отдельный процесс worker, WORKER_* api не читает
		return server.RunHTTP(ctx, "api", hc, logOut, build)
	}
	// журнал предупреждений старта — тот же формат и вывод, что у сервиса (RunService создаёт свой позже)
	startLog := logx.New(logOut, cfg.Log).With("service", "api")
	p, err := prepareEmbedded(cfg, secrets, environ, startLog)
	if err != nil {
		return err
	}
	// второй пул — роль worker; закрывается после возврата RunService, т. е. после остановки фона
	wpool, err := db.Open(ctx, p.DB())
	if err != nil {
		// SIGTERM во время подключения (холодный старт Neon) — штатная остановка, как отмена фона (R11)
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer wpool.Close()
	return server.RunService(ctx, "api", hc, logOut, func(log *slog.Logger, pool *pgxpool.Pool) (server.Service, error) {
		h, err := build(log, pool)
		if err != nil {
			return server.Service{}, err
		}
		wlog := log.With("component", "worker")
		// фон — только на wpool: пул api в воркер не попадает (у роли api нет прав фона, R14)
		return server.Service{Handler: h, Background: func(ctx context.Context) error {
			return workerhost.Run(ctx, p, wpool, wlog, embeddedStop())
		}}, nil
	})
}

// newPlayers — ручки players на пуле api (спека players §6): тот же справочник городов; порты «по делу» (CardAccess,
// спека teams §10.2) — teams.related (соигроки и капитан с заявкой игрока); matches добавит свой.
func newPlayers(pool *pgxpool.Pool, clk clock.Clock, g geo.Service, consent players.ConsentText,
	webOrigin string,
) playershttp.Handler {
	return playershttp.New(players.New(players.Deps{DB: pool, Clock: clk, Geo: g, Consent: consent, WebOrigin: webOrigin,
		CardAccess: []players.CardAccess{teams.RelatedAccess()}}))
}

// newTeams — ручки teams на пуле api (спека teams §6.2): тот же справочник городов, origin веба — для готовой ссылки
// приглашения (тот же API_WEB_PUBLIC_ORIGIN, что у карточки игрока), кольцо кодов ссылок, журнал api — ошибки ключа
// ссылки (team_id, key_id). Операции identity в транзакциях teams (заявка «принимает команду», смена города) — intx на
// том же пуле, клиенте River ins и тех же портах условий (captainChecks), что у ручек identity; me — эти ручки
// (ответ changeMyCity). Подписчики и сверка teams у встроенного воркера — через workerhost, здесь не нужны.
func newTeams(log *slog.Logger, pool *pgxpool.Pool, clk clock.Clock, g geo.Service, consent teams.ConsentText,
	webOrigin string, ring *keys.Ring, ins *river.Client[pgx.Tx], me teamshttp.MeSource,
) (teamshttp.Handler, error) {
	idtx, err := intx.New(intx.Deps{Pool: pool, Clock: clk, Geo: g, River: ins, Log: log, CaptainChecks: captainChecks()})
	if err != nil {
		return teamshttp.Handler{}, err
	}
	return teamshttp.New(teams.New(teams.Deps{DB: pool, Clock: clk, Geo: g, Consent: consent, WebOrigin: webOrigin,
		InviteKeys: ring, Log: log, Identity: idtx}), me), nil
}

// newPitches — ручки pitches на пуле api (спека pitches §6.2): тот же справочник городов, что у geo-ручек и players,
// media — сборка процесса (newMedia: тот же сервис и операции в транзакции, что у тестовых ручек wf_e2e; режим none —
// 503 media.unavailable у загрузки, can_add_photo false). Порты «по делу» (PitchAccess) появятся с matches.
func newPitches(pool *pgxpool.Pool, clk clock.Clock, g geo.Service, mk mediaKit) pitcheshttp.Handler {
	return pitcheshttp.New(pitches.New(pitches.Deps{DB: pool, Clock: clk, Geo: g, Media: mk.svc, MediaTx: mk.tx}))
}

// buildIdentity — ручки identity на пуле api (план I-2, Task 8): хэшер argon2id под семафором по числу ядер (R13),
// оценка риска на лимитере игроков, аттестация и внешние провайдеры выключены до I-3 (R2, R4). Остальное, включая
// клиент River только для вставки, — d вызывающего.
func buildIdentity(log *slog.Logger, pool *pgxpool.Pool, d identity.Deps) (identityhttp.Handler, error) {
	hasher, err := password.NewHasher(password.DefaultParams(), max(1, runtime.GOMAXPROCS(0)))
	if err != nil {
		return identityhttp.Handler{}, err
	}
	assessor, err := risk.NewAssessor(d.Limiter, risk.DefaultPolicies())
	if err != nil {
		return identityhttp.Handler{}, err
	}
	d.Pool, d.Hasher, d.Risk, d.Log = pool, hasher, assessor, log
	d.Attestor, d.Providers = identity.AttestOff{}, identity.NoProviders{}
	return identityhttp.New(d)
}
