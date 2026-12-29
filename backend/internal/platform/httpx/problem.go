// Package httpx — общая HTTP-платформа для api и admin-api: одна реализация на оба бинарника.
package httpx

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

const ContentTypeProblem = "application/problem+json"

// FieldError — нарушение схемы в одном поле запроса (у validation.failed).
// Field — body.<путь через точку>, query.<имя>, path.<имя>, header.<имя>;
// Code — правило схемы: required, minLength, maximum, enum, format, type, pattern…
type FieldError struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

// Problem — ответ об ошибке по RFC 9457. Клиенты переводят текст по Code;
// Title — техническая сводка (http.StatusText), не для показа пользователю.
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Code      string       `json:"code"`
	Detail    string       `json:"detail,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
	// Challenge — задача антибота у humancheck.required (протокол ALTCHA): клиент решает её и
	// повторяет запрос с решением в заголовке X-WF-Humancheck.
	Challenge any `json:"challenge,omitempty"`
	// RetryAfter — через сколько секунд повторить (ratelimit.exceeded); уходит заголовком
	// Retry-After, не в теле.
	RetryAfter int `json:"-"`
	// AttemptsLeft — сколько неудач подряд осталось до блокировки: неверный код второго фактора
	// или текущий пароль (admin-api, спека сотрудников §7). Указатель: 0 — вход закрыт, поле
	// уходит; nil — поля нет.
	AttemptsLeft *int `json:"attempts_left,omitempty"`
	// JobID — id задачи импорта, которая уже стоит в очереди или выполняется (409 geo.import_in_progress админки,
	// R26 плана B): экран находит её и предлагает отменить без памяти клиента. nil — поля нет.
	JobID *int64 `json:"job_id,omitempty"`
	// Reasons — причины отказа машинными значениями (identity.password_weak, identity.captain_ineligible — спека
	// identity §6.6; teams.join_ineligible, teams.handover_ineligible). Пусто — поля нет.
	Reasons []string `json:"reasons,omitempty"`
	// Methods — вторые факторы, которые принимает операция (identity.mfa_required). Пусто — поля нет.
	Methods []string `json:"methods,omitempty"`
	// AvailableAt — когда действие станет доступно, UTC (identity.nickname_change_too_soon,
	// identity.application_cooldown; у teams — *_cooldown, *_too_soon, handover_ineligible, claim_not_allowed). nil — поля
	// нет.
	AvailableAt *time.Time `json:"available_at,omitempty"`
	// BlockedUntil — до какого момента заблокирован аккаунт, UTC (identity.account_blocked); бессрочная
	// блокировка — nil, поля нет.
	BlockedUntil *time.Time `json:"blocked_until,omitempty"`
	// FreeWindows — свободные промежутки поля за сутки матча (matches.pitch_busy). nil — поля нет; пустой список уходит
	// как []: в эти сутки места нет.
	FreeWindows []TimeWindow `json:"free_windows,omitzero"`
	// Limit — какой предел исчерпан (matches.limit_reached): team_upcoming, creator_upcoming, team_day, team_drafts,
	// match_challenges. Пусто — поля нет.
	Limit string `json:"limit,omitempty"`
}

// TimeWindow — промежуток времени [From, To), UTC.
type TimeWindow struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

func WriteProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	writeProblem(w, r, Problem{Status: status, Code: code, Detail: detail})
}

// WriteValidationProblem — 400 validation.failed со списком нарушенных полей.
func WriteValidationProblem(w http.ResponseWriter, r *http.Request, errs []FieldError) {
	writeProblem(w, r, Problem{Status: http.StatusBadRequest, Code: CodeValidationFailed, Errors: errs})
}

// WriteProblemValue — готовая Problem: с задачей антибота, Retry-After.
func WriteProblemValue(w http.ResponseWriter, r *http.Request, p Problem) {
	writeProblem(w, r, p)
}

// ProblemError — ошибка, которая сама знает ответ клиенту: rate limit, антибот,
// идемпотентность, выключенная функция. Хендлер или механизм платформы возвращает её как
// обычную ошибку (можно обёрнутой через %w) — WriteError отвечает её Problem, а не 500.
type ProblemError interface {
	error
	Problem() Problem
}

// Error — ProblemError по статусу и коду.
type Error struct{ p Problem }

// NewError — ProblemError с кодом из codes.go (литерал ловит страж TestProblemCodesAreConstants).
func NewError(status int, code string) *Error {
	return &Error{p: Problem{Status: status, Code: code}}
}

// NewFieldError — 400 validation.failed с одним полем: проверка хендлера, которую схема контракта
// не выражает (q из одних знаков после нормализации) или которую хендлер дублирует явно (NaN в
// координате). Ответ тот же, что у валидатора: field — query.<имя>, path.<имя>, body.<путь>;
// code — правило (type, minLength, maximum…).
func NewFieldError(field, code string) *Error {
	return &Error{p: Problem{Status: http.StatusBadRequest, Code: CodeValidationFailed,
		Errors: []FieldError{{Field: field, Code: code}}}}
}

// NewFieldErrors — 400 validation.failed со всеми нарушенными полями сразу (правила записи сверх схемы, например
// appversion.Validate: админка подсвечивает каждое поле). Пустой список — тоже 400 без полей.
func NewFieldErrors(errs []FieldError) *Error {
	return &Error{p: Problem{Status: http.StatusBadRequest, Code: CodeValidationFailed, Errors: slices.Clone(errs)}}
}

// WithAttemptsLeft — та же ошибка с attempts_left = n (неверный код или пароль): новая *Error,
// исходная не меняется — общие переменные ошибок не получают чужой счётчик.
func (e *Error) WithAttemptsLeft(n int) *Error {
	p := e.p
	p.AttemptsLeft = &n
	return &Error{p: p}
}

// WithJobID — та же ошибка с job_id = id (R26): новая *Error, исходная не меняется.
func (e *Error) WithJobID(id int64) *Error {
	p := e.p
	p.JobID = &id
	return &Error{p: p}
}

// WithReasons — та же ошибка с reasons = r (копия среза): новая *Error, исходная не меняется.
func (e *Error) WithReasons(r ...string) *Error {
	p := e.p
	p.Reasons = slices.Clone(r)
	return &Error{p: p}
}

// WithMethods — та же ошибка с methods = m (копия среза): новая *Error, исходная не меняется.
func (e *Error) WithMethods(m ...string) *Error {
	p := e.p
	p.Methods = slices.Clone(m)
	return &Error{p: p}
}

// WithAvailableAt — та же ошибка с available_at = t в UTC: новая *Error, исходная не меняется.
func (e *Error) WithAvailableAt(t time.Time) *Error {
	p := e.p
	u := t.UTC()
	p.AvailableAt = &u
	return &Error{p: p}
}

// WithBlockedUntil — та же ошибка с blocked_until = t в UTC: новая *Error, исходная не меняется.
func (e *Error) WithBlockedUntil(t time.Time) *Error {
	p := e.p
	u := t.UTC()
	p.BlockedUntil = &u
	return &Error{p: p}
}

// WithFreeWindows — та же ошибка с free_windows = w (копия, время в UTC): новая *Error, исходная не меняется. Пустой w —
// «свободного времени нет» и уходит как []; окна неизвестны — не вызывать.
func (e *Error) WithFreeWindows(w []TimeWindow) *Error {
	p := e.p
	p.FreeWindows = make([]TimeWindow, len(w))
	for i, x := range w {
		p.FreeWindows[i] = TimeWindow{From: x.From.UTC(), To: x.To.UTC()}
	}
	return &Error{p: p}
}

// WithLimit — та же ошибка с limit = code (какой предел исчерпан): новая *Error, исходная не меняется.
func (e *Error) WithLimit(code string) *Error {
	p := e.p
	p.Limit = code
	return &Error{p: p}
}

// WithRetryAfter — та же ошибка с заголовком Retry-After: секунды d вверх, не меньше 1 (контракт:
// minimum 1; 429 identity.resend_too_soon и др.); в теле поля нет. Новая *Error, исходная не меняется.
func (e *Error) WithRetryAfter(d time.Duration) *Error {
	p := e.p
	p.RetryAfter = max(1, int((d+time.Second-1)/time.Second))
	return &Error{p: p}
}

func (e *Error) Error() string { return "httpx: " + e.p.Code }

func (e *Error) Problem() Problem { return e.p }

// WriteError — ответ на ошибку хендлера или middleware: ProblemError — её Problem (в лог не
// пишется: это ожидаемый ответ), иное — 500 internal, причина — только в лог.
func WriteError(log *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	if pe, ok := errors.AsType[ProblemError](err); ok {
		writeProblem(w, r, pe.Problem())
		return
	}
	log.ErrorContext(r.Context(), "handler error", "err", err, "request_id", middleware.GetReqID(r.Context()))
	WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "")
}

func writeProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	p.Type = "about:blank"
	p.Title = http.StatusText(p.Status)
	p.RequestID = middleware.GetReqID(r.Context())
	if p.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(p.RetryAfter))
	}
	w.Header().Set("Content-Type", ContentTypeProblem)
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// RequestErrorHandler — запрос не разобрал сгенерированный код oapi-codegen (биндинг
// параметров в chi-обёртке, декодирование тела в strict-сервере). Обычно до него не доходит:
// ValidateRequests отвечает раньше. Текст ошибки раскрывает устройство сервера — он в лог,
// клиенту — только код.
func RequestErrorHandler(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		log.InfoContext(r.Context(), "request error", "err", err, "request_id", middleware.GetReqID(r.Context()))
		WriteProblem(w, r, http.StatusBadRequest, CodeRequestInvalid, "")
	}
}

// ResponseErrorHandler — хендлер вернул ошибку: WriteError.
func ResponseErrorHandler(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) { WriteError(log, w, r, err) }
}
