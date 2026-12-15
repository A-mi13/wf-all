// Package config — типизированный конфиг бинарников из окружения.
// Каждый бинарник читает только свой префикс и получает только свои настройки.
package config

import (
	"log/slog"
	"net/netip"
	"time"

	"github.com/caarlos0/env/v11"
)

type Log struct {
	Level  slog.Level `env:"LOG_LEVEL" envDefault:"info"`
	Format string     `env:"LOG_FORMAT" envDefault:"json"` // json | text
}

type HTTP struct {
	Addr            string        `env:"HTTP_ADDR,required"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
	// RequestTimeout — крайний срок запроса (спека §6.1): запросы к базе прерываются по нему.
	RequestTimeout time.Duration `env:"REQUEST_TIMEOUT" envDefault:"15s"`
	// DocsEnabled — Swagger UI и контракт на /docs (internal/platform/apidocs): dev-стенд и
	// локальная разработка; на проде выключен.
	DocsEnabled bool `env:"DOCS_ENABLED" envDefault:"false"`
}

type DB struct {
	URL      string `env:"DATABASE_URL,required"`
	MaxConns int32  `env:"DB_MAX_CONNS" envDefault:"10"`
	// SchemaWait — сколько admin-api и воркер ждут при старте, пока версия схемы не дорастёт до вшитой в бинарник
	// (migrate.WaitSchema, план C R3): миграции накатывает только wf-api, сервисы одного коммита выкатываются
	// независимо. 10 минут — меньше 15, за которые Render ждёт проверку здоровья нового инстанса. Команды
	// оператора не ждут (одна проверка); api и мигратор переменную не читают.
	SchemaWait time.Duration `env:"DB_SCHEMA_WAIT" envDefault:"10m"`
}

// Auth — access-токены публичного API (спека §6.2).
type Auth struct {
	// JWTSeeds — сиды Ed25519 (base64, 32 байта) через запятую: первый подписывает, все
	// проверяют. Ротация: новый ключ первым, старый — следом на время жизни access (10 мин).
	JWTSeeds []string `env:"JWT_SEEDS,required" envSeparator:","`
}

// Peer — кому верить заголовкам IP (спека §8.4).
type Peer struct {
	TrustedProxies []netip.Prefix `env:"TRUSTED_PROXIES" envSeparator:","` // балансировщик хостинга
	BFFNets        []netip.Prefix `env:"BFF_NETS" envSeparator:","`        // адреса BFF (Next.js)
	BFFSecrets     []string       `env:"BFF_SECRETS" envSeparator:","`     // секрет BFF ↔ API, ≥ 32 символов
	// ClientIPHeader — заголовок CDN с адресом посетителя (CF-Connecting-IP), только от TrustedProxies
	ClientIPHeader string `env:"CLIENT_IP_HEADER"`
}

// Humancheck — PoW антибота (спека §6.7).
type Humancheck struct {
	Keys      []string      `env:"HUMANCHECK_KEYS,required" envSeparator:","` // HMAC, base64, ≥ 32 байт
	TTL       time.Duration `env:"HUMANCHECK_TTL" envDefault:"5m"`
	MaxNumber int64         `env:"HUMANCHECK_MAX_NUMBER" envDefault:"100000"`
}

type API struct {
	Log        Log
	HTTP       HTTP
	DB         DB
	Auth       Auth
	Peer       Peer
	RateLimits string `env:"RATE_LIMITS"` // переопределения ratelimit.DefaultRules: auth.ip=30/1m:10,…
	Humancheck Humancheck
	// Identity — ключи модуля identity (API_IDENTITY_*, спека identity §11.3).
	Identity Identity `envPrefix:"IDENTITY_"`
	// IPGeoDB — путь к файлу MMDB «город по IP» (DB-IP Lite); пусто — город по IP не определяется.
	IPGeoDB string `env:"IPGEO_DB"`
	// LegalDocuments — текущие версии и ссылки документов (спека identity §3.16):
	// terms=<версия>|<url>,privacy=<версия>|<url>; разбор — identity.ParseLegalDocuments до подключения к базе.
	LegalDocuments string `env:"LEGAL_DOCUMENTS,required,notEmpty"`
	// WellKnown — файлы /.well-known до веба (API_WELLKNOWN_*); пусто — 404.
	WellKnown WellKnown
	// Players — текст согласия на показ карточки всем и origin веба (спека players §11.2).
	Players Players
	// Teams — кольцо кодов ссылок-приглашений и текст согласия капитана (API_TEAMS_*, спека teams §11.1a).
	Teams Teams `envPrefix:"TEAMS_"`
	// EmbedWorker — воркер в процессе api (спека встроенного воркера §3): только dev-стенд без отдельного процесса;
	// прод — отдельный процесс worker. true — читаются WORKER_* (второй пул под ролью worker), false — не читаются.
	EmbedWorker bool `env:"EMBED_WORKER" envDefault:"false"`
}

// Identity — кольца и настройки identity у api. Кольца (keys.Ring) — base64 ≥ 32 байт через запятую, первый —
// текущий. Ротация SecretKeys — docs/deploy-dev.md («новый ключ первым → api identity rekey → старый убрать»).
type Identity struct {
	// SecretKeys — кольцо секретов: коды, TOTP, данные регистрации, токены Apple. То же значение — у воркера
	// (WORKER_IDENTITY_SECRET_KEYS): письма с кодами собирает он.
	SecretKeys []string `env:"SECRET_KEYS,required,notEmpty" envSeparator:","`
	// DeviceKeys — кольцо HMAC устройств (install_id).
	DeviceKeys []string `env:"DEVICE_KEYS,required,notEmpty" envSeparator:","`
	// TOTPIssuer — имя в приложении-аутентификаторе; бренд не финален — значение только в окружении.
	TOTPIssuer string `env:"TOTP_ISSUER,required,notEmpty"`
}

// WellKnown — ассоциация приложений с доменом api до веба (спека identity §9.4, К4).
type WellKnown struct {
	// AppleAppIDs — <TEAMID>.<bundle id> через запятую (apple-app-site-association).
	AppleAppIDs []string `env:"WELLKNOWN_APPLE_APP_IDS" envSeparator:","`
	// Android — <package>=<SHA-256 сертификата>[;…] (assetlinks.json).
	Android string `env:"WELLKNOWN_ANDROID"`
}

// Players — ключи модуля players у api (спека players §11.2). Строки: разбор и проверка — players.ParseConsent и
// players.ParseWebOrigin в cmd/api до подключения к базе (config модули не импортирует); негодное — отказ старта.
type Players struct {
	// Consent — <версия>|<https-ссылка> текста согласия (план players R7); пусто — текста нет: включить показ всем
	// нельзя (players.consent_outdated), уже публичные остаются.
	Consent string `env:"PUBLIC_PROFILE_CONSENT"`
	// WebOrigin — origin веба для ссылки «Поделиться» (схема и хост, без пути); пусто — share_url всегда null.
	WebOrigin string `env:"WEB_PUBLIC_ORIGIN"`
}

// Teams — ключи модуля teams у api (спека teams §11.1a; план teams 1, R6, R18). Воркеру и admin-api не нужны: коды
// ссылок шифрует и читает только api (admin-api видит ссылку без кода).
type Teams struct {
	// InviteKeys — кольцо шифрования кодов ссылок (keys.Ring: base64 ≥ 32 байт через запятую, первый — текущий).
	// Ротация — новый ключ первым → api teams rekey → старый убрать (перешифровка ещё и при чтении ссылки).
	InviteKeys []string `env:"INVITE_KEYS,required,notEmpty" envSeparator:","`
	// CaptainConsent — <версия>|<https-ссылка> текста согласия на показ ника капитана (R6); пусто — текста нет, все
	// капитаны скрыты. Разбор — teams.ParseConsent в cmd/api до подключения к базе (негодное — отказ старта).
	CaptainConsent string `env:"CAPTAIN_CONSENT"`
}

// Admin — API админки: вход сотрудников по cookie-сессии с TOTP (спека среза сотрудников §5),
// письма сотрудникам и их ключи — тоже здесь: всё о сотрудниках исполняет admin-api (решение D3).
type Admin struct {
	Log  Log
	HTTP HTTP
	DB   DB
	// TrustedProxies — балансировщик хостинга (спека §8.4). BFF у admin-api нет — её фронт ходит
	// в API напрямую, поэтому BFF_NETS и BFF_SECRETS у неё не читаются.
	TrustedProxies []netip.Prefix `env:"TRUSTED_PROXIES" envSeparator:","`
	// ClientIPHeader — заголовок CDN с адресом посетителя (CF-Connecting-IP), только от TrustedProxies
	ClientIPHeader string `env:"CLIENT_IP_HEADER"`
	RateLimits     string `env:"RATE_LIMITS"`
	// Origin — единственный origin админки (схема, хост, порт): проверка CSRF (Origin запроса) и
	// ссылки в письмах. В dev — http://127.0.0.1:5173 (Vite проксирует /v1).
	// notEmpty: required ловит только отсутствие переменной, пустое значение — тоже отказ.
	Origin string `env:"ORIGIN,required,notEmpty"`
	// StaffSecretKeys — кольцо ключей секретов сотрудников (keys.Ring: TOTP, коды приглашений,
	// резервные коды, ключ лимита по почте), base64 ≥ 32 байт через запятую: первый — текущий.
	StaffSecretKeys []string `env:"STAFF_SECRET_KEYS,required,notEmpty" envSeparator:","`
	// IPAllowlist — сети, из которых пускают в админку (CIDR через запятую); пусто — выключено.
	IPAllowlist []netip.Prefix `env:"IP_ALLOWLIST" envSeparator:","`
	// CookieSecure — cookie сессии с Secure и префиксом __Host-; false — только dev по http, если
	// браузер не принял __Host- на 127.0.0.1 (решение R6). В проде — только true.
	CookieSecure bool `env:"COOKIE_SECURE" envDefault:"true"`
	// StaticDir — каталог собранной apps/admin: admin-api отдаёт её с того же origin (решение D6);
	// пусто — статику не отдаёт (в dev её отдаёт Vite).
	StaticDir string `env:"STATIC_DIR"`
	// Mail — SMTP писем сотрудникам (ADMIN_MAIL_*): исполнитель очереди staff внутри admin-api.
	Mail Mail
	// WakeAPIURL — адрес wf-api для побудки после успешных мутаций (спека встроенного воркера §8.1): только dev-стенд,
	// где фон спит вместе с api; пусто — выключено. https://<хост> без пути.
	WakeAPIURL string `env:"WAKE_API_URL"`
}

// Mail — SMTP транзакционных писем (спека §6.9); в dev — Mailpit. Воркер читает отдельно:
// config.Load[config.Mail]("WORKER_", …); admin-api — полем Admin.Mail (ADMIN_MAIL_*).
type Mail struct {
	SMTPAddr string `env:"MAIL_SMTP_ADDR,required"`
	From     string `env:"MAIL_FROM,required"`
	Username string `env:"MAIL_SMTP_USERNAME"`
	Password string `env:"MAIL_SMTP_PASSWORD"`
	TLS      string `env:"MAIL_SMTP_TLS" envDefault:"mandatory"` // mandatory | opportunistic | none
}

// Blob — хранилище файлов процесса (спека media §6.4; префиксы API_, WORKER_, ADMIN_). Читается отдельно, как Mail у
// воркера: config.LoadBlob(prefix, environ) — разбор и Validate с признаком прод-образа из того же окружения; разовым
// командам (events replay, geo import) ключи хранилища не нужны. Режимы: fs — dev и e2e (каталог, подпись HMAC,
// пути /_blob и /_media на api), s3 — свой сервер (Garage), none — стенд без хранилища (модуль media отвечает 503).
type Blob struct {
	Backend string `env:"BLOB_BACKEND,required,notEmpty"` // fs | s3 | none
	// FSRoot — общий каталог трёх процессов (dev — ../.tools/blob от backend/), внутри — in, pub, priv.
	FSRoot string `env:"BLOB_FS_ROOT"`
	// FSBaseURL — внешний адрес api, на котором живут /_blob и /_media (R17); у admin-api и воркера — тот же адрес.
	FSBaseURL string `env:"BLOB_FS_BASE_URL"`
	// DevSignKey — ключ подписи путей fs (base64, ≥ 32 байт), одно значение у трёх процессов.
	DevSignKey string `env:"BLOB_DEV_SIGN_KEY"`
	// S3Endpoint — внутренний адрес хранилища; S3PublicEndpoint — внешний, для подписанных ссылок (SigV4 включает хост).
	S3Endpoint       string `env:"BLOB_S3_ENDPOINT"`
	S3PublicEndpoint string `env:"BLOB_S3_PUBLIC_ENDPOINT"`
	S3Region         string `env:"BLOB_S3_REGION"`
	S3BucketIn       string `env:"BLOB_S3_BUCKET_IN"`
	S3BucketPub      string `env:"BLOB_S3_BUCKET_PUB"`
	S3BucketPriv     string `env:"BLOB_S3_BUCKET_PRIV"`
	S3AccessKey      string `env:"BLOB_S3_ACCESS_KEY"`
	S3SecretKey      string `env:"BLOB_S3_SECRET_KEY"`
	// MediaPublicBaseURL — адрес публичных вариантов (домен медиа); у fs выводится из FSBaseURL (PublicBaseURL).
	MediaPublicBaseURL string `env:"MEDIA_PUBLIC_BASE_URL"`
}

// Queues — конкурентность очередей воркера (спека §9.1).
type Queues struct {
	Events      int `env:"QUEUE_EVENTS" envDefault:"10"`
	Lifecycle   int `env:"QUEUE_LIFECYCLE" envDefault:"5"`
	Notify      int `env:"QUEUE_NOTIFY" envDefault:"5"`
	Mail        int `env:"QUEUE_MAIL" envDefault:"2"`
	Stats       int `env:"QUEUE_STATS" envDefault:"2"`
	Media       int `env:"QUEUE_MEDIA" envDefault:"2"`
	Maintenance int `env:"QUEUE_MAINTENANCE" envDefault:"2"`
	// Import — импорт GeoNames (до 30 мин на задачу): своя очередь, не держит слоты maintenance
	Import int `env:"QUEUE_IMPORT" envDefault:"1"`
}

// Relay — раскладка событий outbox (internal/platform/events).
type Relay struct {
	Batch int           `env:"RELAY_BATCH" envDefault:"100"`
	Poll  time.Duration `env:"RELAY_POLL" envDefault:"5s"`
}

// GeoNames — источник городов для импорта geo (спека geo §5.4): только https, лимиты — байты
// на скачиваемый файл и на распакованную запись zip.
type GeoNames struct {
	BaseURL         string `env:"GEONAMES_BASE_URL" envDefault:"https://download.geonames.org"`
	MaxCompressed   int64  `env:"GEONAMES_MAX_COMPRESSED" envDefault:"52428800"`    // 50 МБ
	MaxUncompressed int64  `env:"GEONAMES_MAX_UNCOMPRESSED" envDefault:"209715200"` // 200 МБ
	// CAFile — PEM дополнительного корня для источника (HTTPS-фикстура живого e2e, зеркало с собственным CA); пусто —
	// только системные корни. Файлом, потому что на Windows Go не читает SSL_CERT_FILE (системное хранилище).
	CAFile string `env:"GEONAMES_CA_FILE"`
}

// Worker — без почты: Mail (WORKER_MAIL_*) воркер читает отдельно, только в режиме воркера —
// разовым командам (events replay, geo import) почта не нужна.
type Worker struct {
	Log      Log
	DB       DB
	Queues   Queues
	Relay    Relay
	GeoNames GeoNames
	// GeoImportEnabled — обслуживать ли очередь import (спека §8.2): false — очереди нет в карте River, задачи
	// geo.import ждут (стенд: импорт на бесплатном инстансе не идёт); вид geo.import зарегистрирован всегда
	GeoImportEnabled bool `env:"GEO_IMPORT_ENABLED" envDefault:"true"`
}

// WorkerIdentity — кольцо секретов identity воркера (WORKER_IDENTITY_SECRET_KEYS; то же значение, что
// API_IDENTITY_SECRET_KEYS): письма с кодами. Как Mail — читается только в режиме воркера: разовым командам (events
// replay, geo import) кольцо не нужно и на машину оператора не копируется.
type WorkerIdentity struct {
	SecretKeys []string `env:"IDENTITY_SECRET_KEYS,required,notEmpty" envSeparator:","`
}

// Остановка процессов (план C, R4) — единственное место бюджета: бинарники берут сроки отсюда, тесты бюджета и
// конфигурации стенда (render.yaml) — тоже. Окно между SIGTERM и SIGKILL Render — 30 с (умолчание,
// maxShutdownDelaySeconds не задаём); бюджет процесса — 25 с: 5 с запаса на закрытие пула и выход (pgxpool.Close срока
// не имеет, но к нему HTTP и River уже остановлены и соединения возвращены).
const (
	StopWindow = 30 * time.Second
	StopBudget = 25 * time.Second
	// HardStop — жёсткая остановка River (queue.Stop): ждать задачи после отмены их ctx.
	HardStop = 5 * time.Second
	// AdminRiverSoftStop — мягкая остановка River admin-api после дренажа HTTP (ADMIN_SHUTDOWN_TIMEOUT): письмо в полёте
	// доигрывается; не уложилось — ctx письма отменяется (SMTP обрывает соединение), задача вернётся в повтор.
	AdminRiverSoftStop = 10 * time.Second
	// WorkerRelayStop — срок остановки relay событий (LISTEN и пачка в полёте); не уложился — воркер идёт дальше.
	WorkerRelayStop = 5 * time.Second
	// WorkerRiverSoftStop — мягкая остановка River воркера после relay.
	WorkerRiverSoftStop = 15 * time.Second
	// APIEmbeddedRelayStop, APIEmbeddedRiverSoftStop — сроки встроенного воркера api после дренажа HTTP (R5): дренаж 10 +
	// 2 + 8 + 5 = 25 с — бюджет по умолчанию.
	APIEmbeddedRelayStop     = 2 * time.Second
	APIEmbeddedRiverSoftStop = 8 * time.Second
)

// AdminStopTime — худший срок остановки admin-api при дренаже HTTP drain (ADMIN_SHUTDOWN_TIMEOUT).
func AdminStopTime(drain time.Duration) time.Duration { return drain + AdminRiverSoftStop + HardStop }

// APIEmbeddedStopTime — худший срок остановки api со встроенным воркером при дренаже HTTP drain (API_SHUTDOWN_TIMEOUT).
func APIEmbeddedStopTime(drain time.Duration) time.Duration {
	return drain + APIEmbeddedRelayStop + APIEmbeddedRiverSoftStop + HardStop
}

// WorkerStopTime — худший срок остановки воркера.
func WorkerStopTime() time.Duration { return WorkerRelayStop + WorkerRiverSoftStop + HardStop }

type Migrator struct {
	Log Log
	DB  DB
}

// Load разбирает окружение (os.Environ() в main, срез строк в тестах).
func Load[T any](prefix string, environ []string) (T, error) {
	var cfg T
	err := env.ParseWithOptions(&cfg, env.Options{
		Prefix:      prefix,
		Environment: env.ToMap(environ),
	})
	return cfg, err
}
