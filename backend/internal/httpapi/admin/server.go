package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	geoadmin "wf/backend/internal/geo/admin"
	"wf/backend/internal/httpapi/admin/oapi"
	identityadmin "wf/backend/internal/identity/admin"
	matchesadmin "wf/backend/internal/matches/admin"
	notifyadmin "wf/backend/internal/notify/admin"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/peer"
	playersadmin "wf/backend/internal/players/admin"
	"wf/backend/internal/staff"
	staffadmin "wf/backend/internal/staff/admin"
	teamsadmin "wf/backend/internal/teams/admin"
)

// Server собирает API админки: встраивает хендлеры модулей (internal/<модуль>/admin),
// операции платформы (тег platform) реализует сам. Компилятор ловит и нереализованную
// операцию, и реализованную двумя модулями (неоднозначный метод) — спека §8.2.
// Хендлеры модулей встроены указателями: модуль строит *Handler конструктором, методы — с
// указателем-получателем (собирает NewHandler из Options.Staff, Options.Geo и Options.Identity).
type Server struct {
	*staffHandler // тег staff: вход, сессии, «Мой доступ», роли и доступ сотрудников
	*geoHandler   // тег geo: города для выбора городов модератора
	// тег identity: заявки в капитаны, ПД игроков, сброс 2FA (Options.Identity); нулевой хендлер отвечает 501 на
	// каждую операцию, ещё не реализованную этапом спеки (план I-1, R2; pendingOps)
	*identityHandler
	// тег players: поиск игрока по нику, профиль, очистка текста (Options.Players); нулевой хендлер отвечает 501 на
	// каждую операцию (тесты конвейера); собранный — playersadmin.New (план players, Task 6)
	*playersHandler
	// тег pitches: очередь, карточка, решения по полям, предложениям и фото, слияние (Options.Pitches); нулевой хендлер
	// отвечает 501 на каждую операцию (план pitches, Task 1; pendingPitches)
	*pitchesHandler
	// тег teams: команды, очистка описания, переименование, архив (план teams 1, Task 10), запросы «капитан пропал» (план
	// teams 2, Task 9) — Options.Teams; нулевой хендлер отвечает 501 на каждую операцию
	*teamsHandler
	// тег matches: таблица, карточка, отмена (Options.Matches); нулевой хендлер отвечает 501 на каждую операцию (план
	// matches 1, Task 1а)
	*matchesHandler
	// тег notify: уведомления игрока (Options.Notify); операций в контракте ещё нет (Шаг 0 плана matches 1)
	*notifyHandler

	// операции платформы; нулевые (Server{} в тестах конвейера) — 501 http.not_implemented
	approvals ApprovalService                                    // подтверждения вдвоём
	label     func(context.Context, *auth.Staff) (string, error) // подпись решившего (Staff.Label)
	audit     *pgxpool.Pool                                      // журнал действий, версии приложения (роль admin)
	clock     clock.Clock                                        // время записи версий приложения
	flags     *flags.Store                                       // флаги функций
	// cities — какие из id есть в справочнике geo (geo.Service.ExistingCityIDs, R19): города флага
	cities func(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error)
}

// Псевдонимы — имена встроенных полей: хендлеры модулей называются одинаково (Handler), а имя
// встроенного поля — имя типа. Модуль-реализатора apitest.Owners берёт из пакета типа.
type (
	staffHandler    = staffadmin.Handler
	geoHandler      = geoadmin.Handler
	identityHandler = identityadmin.Handler
	playersHandler  = playersadmin.Handler
	pitchesHandler  = pitchesadmin.Handler
	teamsHandler    = teamsadmin.Handler
	matchesHandler  = matchesadmin.Handler
	notifyHandler   = notifyadmin.Handler
)

var _ oapi.StrictServerInterface = Server{}

var (
	errNotImplemented  = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)
	errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)
	errForbidden       = httpx.NewError(http.StatusForbidden, httpx.CodeForbidden)
)

// requestMeta — strict-middleware операций платформы и geo (сборка ставит его внешним, после Middleware staff):
//   - откуда запрос (IP — peer, User-Agent — httpx.UserAgent: ≤ 512 байт) в ctx — approvals.WithMeta: strict-сервер
//     не передаёт операции *http.Request, а meta модуля staff заполняет только его Middleware и только для операций
//     тега staff (ревью 10a, отказ 3); geo читает approvals.MetaFrom (R20, Task 16 плана B);
//   - auth.ErrSessionInvalid операции (подпись решившего или перепроверка подтверждающего под замком
//     исполнителя approve: сессию погасили или учётку выключили после конвейера) — 401 и стирание cookie
//     clearCookie, как у Middleware staff (ревью 10b m3, уборка №8 m3). Ошибки операций
//     staff сюда приходят уже переведёнными (Problem) — стирания второй раз нет.
func requestMeta(clearCookie *http.Cookie) oapi.StrictMiddlewareFunc {
	return func(f oapi.StrictHandlerFunc, _ string) oapi.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			ctx = approvals.WithMeta(ctx, approvals.Meta{IP: peer.From(ctx).IP, UserAgent: httpx.UserAgent(r)})
			resp, err := f(ctx, w, r, req)
			if err != nil && errors.Is(err, auth.ErrSessionInvalid) {
				http.SetCookie(w, clearCookie)
				return nil, staffadmin.Problem(err)
			}
			return resp, err
		}
	}
}

// metaFrom — IP и User-Agent запроса для аудита решений.
func metaFrom(ctx context.Context) approvals.Meta { return approvals.MetaFrom(ctx) }

// Операции платформы (тег platform): подтверждения вдвоём (спека §4.8) и журнал действий (§5.3). Тонкие:
// запрос → approvals.Service / audit.List → ответ контракта. Ошибки — через staffadmin.Problem (единственный
// перевод ошибок staff и платформы: ProblemError как есть, коды модуля — их статусы, сессия — 401).

const permAuditRead = "audit.log.read"

// approveStaffCodes — коды модуля staff, которыми может ответить approve (x-error-codes approveApproval):
// бизнес-отказы исполнителей, каждый — закоммиченный failed. Иной код staff.* (staff.not_found: исполнитель
// его не порождает, отсутствующая цель — ErrStale) клиенту не уходит — 500 internal (страж
// TestApproveCodesMatchContract сверяет список с контрактом).
var approveStaffCodes = []string{staff.CodeLastOwner, staff.CodeEmailTaken, staff.CodeCityNotFound}

// staffFrom — сотрудник запроса (конвейер). Нет — 401: без сессии до операций платформы не доходят
// (валидатор), это защита в глубину.
func staffFrom(ctx context.Context) (*auth.Staff, error) {
	st, ok := auth.StaffFrom(ctx)
	if !ok {
		return nil, errUnauthenticated
	}
	return st, nil
}

// decider — решающий и его подпись (снимок имени для approvals и журнала). Подпись перечитывает учётку и
// сессию (Staff.Label): выключен или сессия погашена после загрузки конвейером — 401 со стиранием cookie
// (auth.ErrSessionInvalid уходит как есть — переводит requestMeta), роль сменилась — 403, до любых записей.
func (s Server) decider(ctx context.Context) (*auth.Staff, string, error) {
	st, err := staffFrom(ctx)
	if err != nil {
		return nil, "", err
	}
	label, err := s.label(ctx, st)
	if errors.Is(err, auth.ErrSessionInvalid) {
		return nil, "", fmt.Errorf("admin: подпись решившего: %w", err)
	}
	if err != nil {
		return nil, "", staffadmin.Problem(err)
	}
	return st, label, nil
}

// ListApprovals — GET /v1/approvals: входящие (box=incoming — которые можно решить) или свои (mine), новые
// сверху; ожидающий с вышедшим сроком — expired.
func (s Server) ListApprovals(ctx context.Context, req oapi.ListApprovalsRequestObject) (oapi.ListApprovalsResponseObject, error) {
	if s.approvals == nil {
		return nil, errNotImplemented
	}
	st, err := staffFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	var status, cursor string
	var limit int
	if p.Status != nil {
		status = string(*p.Status)
	}
	if p.Cursor != nil {
		cursor = *p.Cursor
	}
	if p.Limit != nil {
		limit = *p.Limit
	}
	list, next, err := s.approvals.List(ctx, st, string(p.Box), status, cursor, limit)
	if err != nil {
		return nil, staffadmin.Problem(err)
	}
	items, err := oapi.ApprovalsOf(list)
	if err != nil {
		return nil, err
	}
	out := oapi.ListApprovals200JSONResponse{Items: items}
	if next != "" {
		out.NextCursor = &next
	}
	return out, nil
}

// ApproveApproval — POST /v1/approvals/{approvalId}/approve: подтверждение и исполнение в одной транзакции.
// 200 — только executed (контракт d347777). Неудача исполнения — ошибка с кодом, запрос уже failed в базе:
// ErrStale (и ErrInitiatorChanged) — 409 platform.approval_stale; бизнес-отказ исполнителя — его код
// (approveStaffCodes); отказ без кода — 500. Срок вышел — expired закоммичен, 409 closed. Под
// Idempotency-Key — одна закоммиченная транзакция (Approve): 409 сохраняется в ключ.
func (s Server) ApproveApproval(ctx context.Context, req oapi.ApproveApprovalRequestObject) (oapi.ApproveApprovalResponseObject, error) {
	if s.approvals == nil {
		return nil, errNotImplemented
	}
	st, label, err := s.decider(ctx)
	if err != nil {
		return nil, err
	}
	var comment string
	if req.Body != nil && req.Body.Comment != nil {
		comment = *req.Body.Comment
	}
	ap, err := s.approvals.Approve(ctx, st, label, metaFrom(ctx), req.ApprovalId, comment)
	if err != nil {
		return nil, approveProblem(ap, err)
	}
	if ap.Status != approvals.StatusExecuted {
		return nil, fmt.Errorf("admin: approve %s без ошибки, но в состоянии %s", ap.ID, ap.Status)
	}
	out, err := oapi.ApprovalOf(ap)
	if err != nil {
		return nil, err
	}
	return oapi.ApproveApproval200JSONResponse(out), nil
}

// approveProblem — ошибка approve клиенту: код staff.* — только из approveStaffCodes, иной — 500 (без
// обёртки %w: Problem не должен узнать в нём код модуля); отказ исполнителя модуля не из staff с кодом (запрос
// уже закоммичен failed, код — в его error) — 409 platform.approval_stale: бизнес-кодов модулей у approve нет
// (R4, x-error-codes approveApproval не растёт; ревью G4, Task 13); остальное — decisionProblem.
func approveProblem(ap approvals.Approval, err error) error {
	if code, ok := staff.CodeOf(err); ok && !slices.Contains(approveStaffCodes, code) {
		return fmt.Errorf("admin: approve: исполнитель вернул код %s вне x-error-codes approveApproval", code)
	}
	if pe, ok := errors.AsType[httpx.ProblemError](err); ok && ap.Status == approvals.StatusFailed &&
		moduleCode(pe.Problem().Code) {
		return approvals.ErrStale
	}
	return decisionProblem("approve", err)
}

// moduleCode — код бизнес-ошибки модуля, кроме staff (у staff свой список approveStaffCodes): не платформы
// (platform.*, auth.*, validation.*, http.*, …) — у них префикс из httpx.PlatformCodes.
func moduleCode(code string) bool {
	if strings.HasPrefix(code, "staff.") {
		return false
	}
	for _, c := range httpx.PlatformCodes {
		if prefix, _, ok := strings.Cut(c, "."); ok && strings.HasPrefix(code, prefix+".") {
			return false
		}
	}
	return true
}

// decisionProblem — ошибка решения (approve, reject, cancel) клиенту. auth.ErrSessionInvalid уходит как есть,
// обёрнутой: её переводит requestMeta — 401 со стиранием cookie, как у подписи решившего (decider). Так у approve
// отвечает перепроверка подтверждающего под замком исполнителя (сессию погасили или учётку выключили после
// подписи, уборка №8 m3); reject и cancel её сейчас не порождают — перевод общий, чтобы новая перепроверка не
// дала 401 без стирания. Заменённая сессия (auth.ErrSessionReplaced) — через Problem: 401 без стирания (в
// браузере уже новая cookie). Остальное — Problem.
func decisionProblem(op string, err error) error {
	if errors.Is(err, auth.ErrSessionInvalid) {
		return fmt.Errorf("admin: %s: %w", op, err)
	}
	return staffadmin.Problem(err)
}

// RejectApproval — POST /v1/approvals/{approvalId}/reject: отклонение с обязательным комментарием.
func (s Server) RejectApproval(ctx context.Context, req oapi.RejectApprovalRequestObject) (oapi.RejectApprovalResponseObject, error) {
	if s.approvals == nil {
		return nil, errNotImplemented
	}
	st, label, err := s.decider(ctx)
	if err != nil {
		return nil, err
	}
	var comment string
	if req.Body != nil {
		comment = req.Body.Comment
	}
	ap, err := s.approvals.Reject(ctx, st, label, metaFrom(ctx), req.ApprovalId, comment)
	if err != nil {
		return nil, decisionProblem("reject", err)
	}
	out, err := oapi.ApprovalOf(ap)
	if err != nil {
		return nil, err
	}
	return oapi.RejectApproval200JSONResponse(out), nil
}

// CancelApproval — POST /v1/approvals/{approvalId}/cancel: инициатор отзывает свой ожидающий запрос; чужой —
// 404 (существование не раскрывается).
func (s Server) CancelApproval(ctx context.Context, req oapi.CancelApprovalRequestObject) (oapi.CancelApprovalResponseObject, error) {
	if s.approvals == nil {
		return nil, errNotImplemented
	}
	st, label, err := s.decider(ctx)
	if err != nil {
		return nil, err
	}
	ap, err := s.approvals.Cancel(ctx, st, label, metaFrom(ctx), req.ApprovalId)
	if err != nil {
		return nil, decisionProblem("cancel", err)
	}
	out, err := oapi.ApprovalOf(ap)
	if err != nil {
		return nil, err
	}
	return oapi.CancelApproval200JSONResponse(out), nil
}

// GetMenuCounts — GET /v1/menu-counts: счётчики пунктов меню одним запросом (план matches 1, R27). Контракт до кода:
// считает их Task 12.
func (s Server) GetMenuCounts(context.Context, oapi.GetMenuCountsRequestObject) (oapi.GetMenuCountsResponseObject, error) {
	return nil, errNotImplemented
}

// ListAudit — GET /v1/audit: журнал, новые сверху. Модератору (право scoped) — записи его городов и свои:
// скоуп по GrantScoped, а не по len(CityIDs) — модератору всегда не-nil срез (без городов — только свои
// записи, ⚠️ 3b). from не раньше to — 400 query.from range. Чтение журнала не аудируется.
func (s Server) ListAudit(ctx context.Context, req oapi.ListAuditRequestObject) (oapi.ListAuditResponseObject, error) {
	if s.audit == nil {
		return nil, errNotImplemented
	}
	st, err := staffFrom(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	p := audit.ListParams{}
	switch st.Grant(permAuditRead) {
	case auth.GrantDeny:
		return nil, errForbidden
	case auth.GrantScoped:
		p.CityIDs, p.OwnStaffID = append(make([]uuid.UUID, 0, len(st.CityIDs)), st.CityIDs...), st.StaffID
	}
	if q.ActorStaffId != nil {
		p.ActorStaffID = *q.ActorStaffId
	}
	if q.ActionPrefix != nil {
		p.ActionPrefix = *q.ActionPrefix
	}
	if q.ObjectType != nil {
		p.ObjectType = *q.ObjectType
	}
	if q.ObjectId != nil {
		p.ObjectID = *q.ObjectId
	}
	if q.From != nil {
		p.From = q.From.UTC()
	}
	if q.To != nil {
		p.To = q.To.UTC()
	}
	if q.From != nil && q.To != nil && !p.From.Before(p.To) {
		return nil, httpx.NewFieldError("query.from", "range")
	}
	if q.Cursor != nil {
		p.Cursor = *q.Cursor
	}
	if q.Limit != nil {
		p.Limit = *q.Limit
	}
	items, next, err := audit.List(ctx, s.audit, p)
	if err != nil {
		return nil, err // в том числе page.ErrBadCursor — 400 по query.cursor
	}
	out := oapi.ListAudit200JSONResponse{Items: make([]oapi.AuditRecord, 0, len(items))}
	for _, r := range items {
		rec, err := auditOut(r)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, rec)
	}
	if next != "" {
		out.NextCursor = &next
	}
	return out, nil
}

// auditOut — AuditRecord: пустые значения — null; before/after — объекты (уже маскированы при записи).
func auditOut(r audit.Record) (oapi.AuditRecord, error) {
	before, err := jsonObject(r.Before)
	if err != nil {
		return oapi.AuditRecord{}, fmt.Errorf("admin: журнал %s, before: %w", r.ID, err)
	}
	after, err := jsonObject(r.After)
	if err != nil {
		return oapi.AuditRecord{}, fmt.Errorf("admin: журнал %s, after: %w", r.ID, err)
	}
	return oapi.AuditRecord{
		Id: r.ID, Action: r.Action, ObjectType: r.ObjectType, CreatedAt: r.CreatedAt.UTC(),
		ActorStaffId: optID(r.ActorStaffID), ActorUserId: optID(r.ActorUserID),
		ActorLabel: optText(r.ActorLabel), ActorRole: optText(r.ActorRole),
		ObjectId: optID(r.ObjectID), ScopeCityId: optID(r.ScopeCityID),
		Before: before, After: after,
		Reason: optText(r.Reason), Ip: optText(r.IP), UserAgent: optText(r.UserAgent),
	}, nil
}

// jsonObject — JSON-объект как карта; NULL или null — nil (null в ответе).
func jsonObject(raw json.RawMessage) (*map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func optID(u uuid.UUID) *uuid.UUID {
	if u == uuid.Nil {
		return nil
	}
	return &u
}

func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
