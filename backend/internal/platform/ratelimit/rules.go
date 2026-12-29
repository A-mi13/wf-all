package ratelimit

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// ClassPolicy — политики класса ручек по ключам; нулевая — ключ не ограничивается.
type ClassPolicy struct {
	IP, User, Device Policy
}

// Rules — политики по классам: класс операции — x-rate-limit контракта, без него — default.
type Rules map[string]ClassPolicy

const DefaultClass = "default"

// DefaultRules — стартовые политики. IP щедрее пользователя: за одним адресом мобильного
// оператора (CGNAT) — многие. auth — вход, регистрация, коды: перебор паролей и рассылки.
// geo_nearest — автоопределение города (спека geo §4.2). staff_auth — вход в админку (спека
// сотрудников §4.6). auth_send, auth_refresh, auth_check, account_secure — вход и аккаунт игрока (спека
// identity §6.4). profile_write, public_read — профиль и публичная карточка игрока (спека players §6.3).
// pitch_write, photo_report — запись справочника полей и жалоба на фото (спека pitches §6.3). team_write, team_invite,
// team_join, team_manage, team_invite_preview — команды: запись, приглашения и ссылки, вступление, решения капитана по
// составу, анонимное превью ссылки (спека teams §6.3). match_write, match_join, pitch_busy — матчи: ведущий, игрок,
// занятость поля (спека matches §6.3).
func DefaultRules() Rules {
	return Rules{
		DefaultClass: {
			IP:     Policy{Limit: 600, Period: time.Minute, Burst: 120},
			User:   Policy{Limit: 300, Period: time.Minute, Burst: 60},
			Device: Policy{Limit: 300, Period: time.Minute, Burst: 60},
		},
		"auth": {
			IP:     Policy{Limit: 60, Period: time.Minute, Burst: 20},
			Device: Policy{Limit: 20, Period: time.Minute, Burst: 10},
		},
		// спека identity §6.4: отправка писем с кодами — регистрация, сброс пароля, повтор кода, смена почты
		"auth_send": {
			IP:     Policy{Limit: 10, Period: time.Minute, Burst: 5},
			User:   Policy{Limit: 5, Period: time.Minute, Burst: 3},
			Device: Policy{Limit: 5, Period: time.Minute, Burst: 3},
		},
		// обновление токена: за одним адресом CGNAT много людей — IP щедрый, устройство строже
		"auth_refresh": {
			IP:     Policy{Limit: 300, Period: time.Minute, Burst: 60},
			Device: Policy{Limit: 30, Period: time.Minute, Burst: 10},
		},
		// проверка доступности ника при вводе
		"auth_check": {
			IP:     Policy{Limit: 60, Period: time.Minute, Burst: 20},
			Device: Policy{Limit: 30, Period: time.Minute, Burst: 10},
		},
		// чувствительные операции аккаунта: смена ника, пароля, почты, 2FA, ключи доступа, удаление
		"account_secure": {
			IP:   Policy{Limit: 60, Period: time.Minute, Burst: 20},
			User: Policy{Limit: 10, Period: time.Minute, Burst: 5},
		},
		// автоопределение города по точке (спека geo §4.2): ручка анонимная — только по IP;
		// приложение спрашивает на старте и по кнопке «определить», не на каждый ввод
		"geo_nearest": {
			IP: Policy{Limit: 30, Period: time.Minute, Burst: 10},
		},
		// вход в админку и шаги второго фактора (спека сотрудников §4.6, §5.1): /v1/staff/auth/*.
		// По IP — перебор паролей и кодов (тот же ключ считает отказы сессии — перебор cookie), по
		// сотруднику (staff:<id>) — шаги второго фактора одной сессии
		"staff_auth": {
			IP:   Policy{Limit: 30, Period: time.Minute, Burst: 15},
			User: Policy{Limit: 20, Period: time.Minute, Burst: 10},
		},
		// билеты загрузки (спека media §3.11): x-rate-limit операции владельца «начать загрузку» — час игрока и адреса
		"media_upload": {
			IP:   Policy{Limit: 60, Period: time.Hour},
			User: Policy{Limit: 30, Period: time.Hour},
		},
		// билеты за сутки игрока (R19): счёт ведёт media.Service.NewUpload через Limiter (SubjectKey), не конвейер
		"media_upload_day": {
			User: Policy{Limit: 100, Period: 24 * time.Hour},
		},
		// объём за сутки игрока по заявленным байтам (R19): Limit — байты за Period. Вес у Limiter нет (Allow/Add — один
		// интервал), поэтому NewUpload считает сумму запросом к media_objects под замком незавершённых, а политика —
		// только предел и окно
		"media_bytes_day": {
			User: Policy{Limit: 200 << 20, Period: 24 * time.Hour},
		},
		// правка своего профиля игрока и его видимости (спека players §6.3)
		"profile_write": {
			User: Policy{Limit: 30, Period: time.Minute, Burst: 10},
		},
		// публичная карточка игрока гостю (спека players §6.3): ручка анонимная — только по IP (за BFF — X-WF-Client-IP);
		// порог высокий намеренно — краулеры превью мессенджеров ходят из общих пулов адресов
		"public_read": {
			IP: Policy{Limit: 600, Period: time.Minute, Burst: 120},
		},
		// поле, его правка, предложение правки и фото (спека pitches §6.3): капитан добавляет поле и пару фото за
		// минуту, предложения штучные; спам сдерживает ещё и предел 5 полей на проверке
		"pitch_write": {
			User: Policy{Limit: 30, Period: time.Hour, Burst: 10},
		},
		// жалоба на фото поля (спека pitches §6.3, П9): редкое действие, выше — уже засыпание очереди
		"photo_report": {
			User: Policy{Limit: 10, Period: time.Hour, Burst: 5},
		},
		// команды (спека teams §6.3): создание, правка, переименование, роспуск, видимость капитана, капитанство
		"team_write": {
			User: Policy{Limit: 20, Period: time.Hour, Burst: 5},
		},
		// приглашения по нику и ссылка-приглашение
		"team_invite": {
			User: Policy{Limit: 30, Period: time.Hour, Burst: 10},
		},
		// заявки, вступление по коду, принятие и отказ игрока, выход
		"team_join": {
			User: Policy{Limit: 20, Period: time.Hour, Burst: 5},
		},
		// решения капитана и вице по составу: заявки, удаление, позиции, номера, вице (Р62)
		"team_manage": {
			User: Policy{Limit: 120, Period: time.Hour, Burst: 30},
		},
		// анонимное превью ссылки-приглашения: только по IP — против перебора кодов (веб за BFF — X-WF-Client-IP)
		"team_invite_preview": {
			IP: Policy{Limit: 60, Period: time.Minute, Burst: 20},
		},
		// матчи (спека matches §6.3): ведущий — создание, правка, публикация, состав, приглашения, вызовы
		"match_write": {
			User: Policy{Limit: 120, Period: time.Hour, Burst: 30},
		},
		// игрок — запись, выход, предложения очереди, своё место и отметки
		"match_join": {
			User: Policy{Limit: 60, Period: time.Hour, Burst: 20},
		},
		// занятость поля — ведущий листает дни и поля; перебор выдавал бы чужие матчи, поэтому отдельно
		"pitch_busy": {
			User: Policy{Limit: 120, Period: time.Hour, Burst: 30},
		},
		// фоновые GET сотрудника (X-WF-Background: 1 — счётчики меню, плитки главной): класс выбирает конвейер
		// admin-api по заголовку, а не x-rate-limit операции (одна операция бывает фоновой и нет), — опрос не
		// тратит обычный лимит сотрудника и ограничен своим. Всплеск сотрудника 60 (решение пользователя 08.12): полная
		// загрузка раздела — 3 счётчика меню (подтверждения, капитаны, площадки), главная — ещё плитки (до 7 фоновых);
		// при 30 обход разделов полными загрузками (prod.spec) упирался в 429 на 8-м разделе
		ClassStaffBackground: {
			IP:   Policy{Limit: 600, Period: time.Minute, Burst: 120},
			User: Policy{Limit: 60, Period: time.Minute, Burst: 60},
		},
	}
}

// ClassStaffBackground — класс фоновых GET сотрудника admin-api (X-WF-Background: 1).
const ClassStaffBackground = "staff_background"

// AdminRules — умолчания admin-api: общие правила, но всплеск default.user 120 — полная загрузка раздела
// одним сотрудником (me, счётчики меню, 2–5 чтений раздела) упиралась во всплеск 60 public API.
func AdminRules() Rules {
	r := DefaultRules()
	cp := r[DefaultClass]
	cp.User.Burst = 120
	r[DefaultClass] = cp
	return r
}

// Validate — на старте api: класс default есть (ручки без x-rate-limit), все политики всех
// классов валидны. Невалидная политика в работе дала бы ошибку Allow, а Middleware при ошибке
// пропускает запрос — лимит молча не работал бы.
func (r Rules) Validate() error {
	var errs []error
	if _, ok := r[DefaultClass]; !ok {
		errs = append(errs, fmt.Errorf("ratelimit: нет класса %s", DefaultClass))
	}
	for _, class := range slices.Sorted(maps.Keys(r)) {
		cp := r[class]
		for _, k := range []struct {
			name string
			p    Policy
		}{{"ip", cp.IP}, {"user", cp.User}, {"device", cp.Device}} {
			if err := k.p.Validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s.%s: %w", class, k.name, err))
			}
		}
	}
	return errors.Join(errs...)
}

var (
	classRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	ruleRe  = regexp.MustCompile(`^(\d+)/([0-9a-z]+)(?::(\d+))?$`)
)

// ParseRules — переопределения из окружения поверх base, через запятую:
// <класс>.<ip|user|device>=<лимит>/<период>[:<всплеск>] или =off. Пример:
// "auth.ip=30/1m:10,default.device=off". base не меняется.
func ParseRules(s string, base Rules) (Rules, error) {
	out := maps.Clone(base)
	if out == nil {
		out = Rules{}
	}
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		name, value, ok := strings.Cut(item, "=")
		class, key, ok2 := strings.Cut(name, ".")
		if !ok || !ok2 || !classRe.MatchString(class) {
			return nil, fmt.Errorf("ratelimit: %q — нужен <класс>.<ключ>=<лимит>/<период>[:<всплеск>]", item)
		}
		var p Policy
		if value != "off" {
			m := ruleRe.FindStringSubmatch(value)
			if m == nil {
				return nil, fmt.Errorf("ratelimit: %q — значение не <лимит>/<период>[:<всплеск>] и не off", item)
			}
			var err error
			if p.Limit, err = strconv.Atoi(m[1]); err != nil {
				return nil, fmt.Errorf("ratelimit: %q — лимит: %w", item, err)
			}
			if p.Period, err = time.ParseDuration(m[2]); err != nil {
				return nil, fmt.Errorf("ratelimit: %q — период: %w", item, err)
			}
			if m[3] != "" {
				if p.Burst, err = strconv.Atoi(m[3]); err != nil {
					return nil, fmt.Errorf("ratelimit: %q — всплеск: %w", item, err)
				}
			}
			if p.Limit == 0 {
				return nil, fmt.Errorf("ratelimit: %q — лимит 0; выключить ключ — off", item)
			}
			if err := p.Validate(); err != nil {
				return nil, fmt.Errorf("ratelimit: %q: %w", item, err)
			}
		}
		cp := out[class]
		switch key {
		case "ip":
			cp.IP = p
		case "user":
			cp.User = p
		case "device":
			cp.Device = p
		default:
			return nil, fmt.Errorf("ratelimit: %q — ключ %q, нужен ip, user или device", item, key)
		}
		out[class] = cp
	}
	return out, nil
}

// StrayClasses — классы правил, которых нет ни в DefaultRules, ни в x-rate-limit контракта:
// опечатка в API_RATE_LIMITS / ADMIN_RATE_LIMITS (atuh.ip=…), переопределение молча не
// действовало бы. Классы — по алфавиту.
func StrayClasses(spec *openapi3.T, r Rules) []string {
	known := DefaultRules()
	used := map[string]bool{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if class, _ := op.Extensions["x-rate-limit"].(string); class != "" {
				used[class] = true
			}
		}
	}
	var out []string
	for class := range r {
		if _, ok := known[class]; !ok && !used[class] {
			out = append(out, class)
		}
	}
	slices.Sort(out)
	return out
}

// UnknownClasses — операции, чей x-rate-limit не описан в правилах: «<МЕТОД> <путь>: x-rate-limit <класс>».
// Расширение есть, но не непустая строка (5, "", список), — тоже нарушение (P22): Middleware
// отправил бы такую операцию в default, и опечатка контракта молча снимала бы с неё лимит.
func UnknownClasses(spec *openapi3.T, r Rules) []string {
	var out []string
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			raw, declared := op.Extensions["x-rate-limit"]
			if !declared {
				continue
			}
			class, _ := raw.(string)
			if class == "" {
				out = append(out, fmt.Sprintf("%s %s: x-rate-limit — не непустая строка", method, path))
				continue
			}
			if _, ok := r[class]; !ok {
				out = append(out, fmt.Sprintf("%s %s: x-rate-limit %s", method, path, class))
			}
		}
	}
	slices.Sort(out)
	return out
}
