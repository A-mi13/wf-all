// Package perm — каталог прав сотрудников и матрица ролей (docs/05-ролевая-модель.md; спека среза
// «Сотрудники и админка geo» §2): ключи прав, значения по ролям, права роли для сессии сотрудника,
// таблица документа и каталог для стража контракта admin. Модуль, которому нужны свои права,
// добавляет строки в rows своим коммитом и запускает ./task gen.
package perm

import (
	"maps"

	"wf/backend/internal/platform/auth"
)

// Role — роль сотрудника (staff_roles.role). У сотрудника ровно одна роль.
type Role string

const (
	Owner     Role = "owner"     // владелец: всё, включая выдачу прав
	Admin     Role = "admin"     // админ: операционное управление
	Moderator Role = "moderator" // модератор: очереди, жалобы, ограничения — в своих городах
	Support   Role = "support"   // поддержка: только чтение
)

// Roles — все роли в порядке столбцов матрицы.
var Roles = []Role{Owner, Admin, Moderator, Support}

// Служебные значения x-permission — не права каталога (docs/05, «Где проверяется право»).
const (
	Anonymous = "anonymous" // без сессии; у операции security: []
	Session   = "session"   // сессия любой стадии; стадию проверяет сценарий
	Self      = "self"      // активная сессия без Reauth; своё («Мой доступ»)
	Handler   = "handler"   // право зависит от тела или цели: x-permission-any, точно решает сценарий
)

// Service — служебные значения x-permission в порядке документа.
var Service = []string{Anonymous, Session, Self, Handler}

// Permission — право каталога.
type Permission struct {
	Key       string // <модуль>.<ресурс>.<действие>
	Title     string // по-русски, для таблицы docs/05
	Mutating  bool   // меняет состояние; false — только чтение (действие read или search)
	CityBound bool   // объект права принадлежит городу: только у таких прав бывает scoped (модератор — свои города)
	Draft     bool   // строка будущего модуля: только в документе; в контракте и правах ролей её нет
}

const (
	deny   = auth.GrantDeny
	allow  = auth.GrantAllow
	scoped = auth.GrantScoped
	dual   = auth.GrantDual
)

// row — строка матрицы: право и значения по ролям в порядке Roles.
type row struct {
	p Permission
	g [4]auth.Grant
}

func reading(key, title string, owner, admin, moderator, support auth.Grant) row {
	return row{Permission{Key: key, Title: title}, [4]auth.Grant{owner, admin, moderator, support}}
}

func changing(key, title string, owner, admin, moderator, support auth.Grant) row {
	return row{Permission{Key: key, Title: title, Mutating: true}, [4]auth.Grant{owner, admin, moderator, support}}
}

// city — право над объектом города (город, район, запись журнала, заявка, жалоба): у него бывает scoped,
// и конвейер или сценарий сверяет город объекта с городами модератора.
func city(r row) row {
	r.p.CityBound = true
	return r
}

// draft — строка будущего модуля (макет 07, «Роли и доступ»): значения уточнит спека модуля.
func draft(r row) row {
	r.p.Draft = true
	return r
}

// rows — каталог в порядке документа: права среза (спека §2.5 дословно), затем черновые.
// Столбцы: владелец, админ, модератор, поддержка.
var rows = []row{
	// staff — сотрудники и роли
	reading("staff.roles.read", "матрица ролей и прав", allow, allow, allow, allow),
	reading("staff.accounts.read", "список сотрудников и карточка", allow, allow, deny, deny),
	changing("staff.roles.grant_elevated", "выдать роль владельца или админа", dual, deny, deny, deny),
	changing("staff.roles.grant", "выдать роль модератора или поддержки, добавить модератору город", dual, dual, deny, deny),
	changing("staff.roles.revoke_owner", "снять владельца (выключить учётку)", dual, deny, deny, deny),
	changing("staff.roles.revoke_admin", "снять админа (выключить учётку)", allow, deny, deny, deny),
	changing("staff.roles.revoke", "снять модератора или поддержку, убрать модератору город", allow, allow, deny, deny),
	changing("staff.access.reset_elevated", "сбросить доступ владельцу или админу", dual, deny, deny, deny),
	changing("staff.access.reset", "сбросить доступ модератору или поддержке", dual, dual, deny, deny),
	changing("staff.invites.resend", "отправить приглашение повторно", allow, allow, deny, deny),
	changing("staff.sessions.revoke", "завершить чужие сессии (админ — только модераторов и поддержки)", allow, allow, deny, deny),
	// спека identity §7.6 (U5, К3): связь сотрудника с его учёткой игрока — только запрет решений о себе
	changing("staff.player_links.manage", "привязать к сотруднику его учётку игрока (запрет решений о себе)", allow, deny,
		deny, deny),
	// журнал действий
	city(reading("audit.log.read", "читать журнал действий (модератор — свои города и свои записи)", allow, allow, scoped, allow)),
	// geo — справочник городов
	reading("geo.places.search", "искать места GeoNames", allow, allow, deny, deny),
	city(reading("geo.cities.read", "города и районы", allow, allow, scoped, allow)),
	changing("geo.cities.activate", "открыть город", allow, allow, deny, deny),
	city(changing("geo.cities.manage", "статус, slug и привязка geoname_id города", allow, allow, deny, deny)),
	city(changing("geo.cities.rename", "названия города по языкам", allow, allow, scoped, deny)),
	city(changing("geo.districts.manage", "районы города", allow, allow, scoped, deny)),
	reading("geo.countries.read", "страны и их правила", allow, allow, allow, allow),
	changing("geo.countries.manage", "включение страны и прочие её поля (телефонный код, неделя, названия)", allow,
		allow, deny, deny),
	// U7 (docs/05, 5.3) и решение пользователя 27.10: создание страны, валюта, пороги и выключение — всегда вдвоём
	changing("geo.countries.rules", "создание страны, валюта, возрастные пороги и выключение страны", dual, dual,
		deny, deny),
	reading("geo.imports.read", "журнал импорта GeoNames", allow, allow, deny, allow),
	changing("geo.imports.run", "запустить импорт GeoNames", allow, allow, deny, deny),
	// platform — версии приложения и флаги функций
	reading("platform.versions.read", "версии приложения", allow, allow, allow, allow),
	changing("platform.versions.manage", "минимальная и рекомендуемая версия, ссылка на стор", allow, allow, deny, deny),
	reading("platform.flags.read", "флаги функций", allow, allow, allow, allow),
	changing("platform.flags.manage", "переключать флаги функций по городам", allow, allow, deny, deny),
	// identity — заявки в капитаны, ПД игроков, сброс 2FA (спека identity §7.2)
	city(reading("identity.captain_applications.read", "очередь и карточки заявок в капитаны", allow, allow, scoped, allow)),
	city(changing("identity.captain_applications.decide", "одобрять и отклонять заявки в капитаны", allow, allow, scoped,
		deny)),
	city(reading("identity.pii.read", "почта и телефон игрока, поиск по почте; каждое чтение — в журнал, с причиной", allow,
		allow, scoped, allow)),
	// решение пользователя 13.11 (В1): сброс 2FA — только вдвоём; отмена назначенного сброса — по тому же праву сразу
	changing("identity.mfa.reset", "сбросить 2FA игрока, потерявшего все факторы; отмена назначенного сброса", dual, dual,
		deny, deny),
	// players — профиль игрока без контактов и даты рождения (спека players §7.1); чтение — с причиной и журналом
	city(reading("players.profiles.read", "профиль игрока без ПД: поля, видимость, журнал согласий (даты, версии, наборы)",
		allow, allow, scoped, allow)),
	city(changing("players.profiles.moderate", "очистить свободный текст профиля (имя, клуб, девиз) с причиной", allow,
		allow, scoped, deny)),
	// pitches — справочник полей (спека pitches §7.1, U8, П5): публикация и слияние — разные права; комментарии жалоб на
	// фото — отдельное чтение (Р36: свободный текст, возможны ПД изображённого; поддержке — нет)
	city(reading("pitches.pitches.read", "очередь новых полей и правок, карточка поля с автором, поиск полей", allow, allow,
		scoped, allow)),
	city(changing("pitches.pitches.moderate", "публиковать и отклонять поля, решать предложения правок, править и закрывать поле, снимать фото",
		allow, allow, scoped, deny)),
	city(changing("pitches.pitches.merge", "объединить дубль с основным полем (необратимо)", dual, dual, deny, deny)),
	city(reading("pitches.photo_reports.read", "комментарии жалоб на фото поля (свободный текст, возможны ПД изображённого)",
		allow, allow, scoped, deny)),
	// teams — команды (спека teams §7.1, R15 плана teams 1): чтение — и поддержке; очистка описания, принудительное
	// переименование и архив — модерация своих городов; решения по запросам «капитан пропал» (часть 2) — отдельное право
	city(reading("teams.teams.read", "команды: таблица, карточка с составом (ники, без возраста), история адресов", allow,
		allow, scoped, allow)),
	city(changing("teams.teams.moderate", "очистить описание, переименовать принудительно и отправить команду в архив с причиной",
		allow, allow, scoped, deny)),
	city(changing("teams.captaincy.decide", "одобрять и отклонять запросы «капитан пропал»", allow, allow, scoped, deny)),
	// matches — матчи (спека matches §7): чтение — и поддержке (детский матч и поле «на проверке» — под маской гостя);
	// отмена — модератор города поля, одним человеком
	city(reading("matches.matches.read", "матчи: таблица, карточка с составом (ники, без возраста) и журналом", allow, allow,
		scoped, allow)),
	city(changing("matches.matches.moderate", "отменить матч с причиной", allow, allow, scoped, deny)),

	// черновые строки будущих модулей (макет 07, «Роли и доступ»)
	draft(city(reading("moderation.reports.read", "читать жалобы и споры", allow, allow, scoped, allow))),
	draft(city(changing("moderation.reports.resolve", "решать жалобы и споры с формулировкой", allow, allow, scoped, deny))),
	draft(city(changing("moderation.restrictions.apply", "накладывать ограничения до 30 дней", allow, allow, scoped, deny))),
	draft(changing("moderation.bans.issue", "блокировать навсегда, без срока", dual, dual, deny, deny)),
	draft(city(changing("results.reports.annul", "аннулировать протокол матча (снятие голов у всех)", dual, dual, deny, deny))),
	draft(changing("economy.catalog.manage", "каталог косметики, подписок и наград", allow, allow, deny, deny)),
	draft(changing("economy.credits.grant", "ручное начисление кредитов и очков", dual, dual, deny, deny)),
}

var catalog, matrix, byKey, grants = build(rows)

// Catalog — все права в порядке строк документа. Только для чтения.
var Catalog = catalog

// Matrix — ключ права → роль → значение, полная по Catalog × Roles (черновые строки тоже). Только для
// чтения.
var Matrix = matrix

func build(rs []row) ([]Permission, map[string]map[Role]auth.Grant, map[string]Permission, map[Role]map[string]auth.Grant) {
	catalog := make([]Permission, 0, len(rs))
	matrix := make(map[string]map[Role]auth.Grant, len(rs))
	index := make(map[string]Permission, len(rs))
	byRole := make(map[Role]map[string]auth.Grant, len(Roles))
	for _, r := range Roles {
		byRole[r] = map[string]auth.Grant{}
	}
	for _, rw := range rs {
		if _, dup := index[rw.p.Key]; dup {
			panic("perm: право " + rw.p.Key + " объявлено дважды")
		}
		catalog = append(catalog, rw.p)
		index[rw.p.Key] = rw.p
		values := make(map[Role]auth.Grant, len(Roles))
		for i, role := range Roles {
			values[role] = rw.g[i]
			if !rw.p.Draft && rw.g[i] != auth.GrantDeny {
				byRole[role][rw.p.Key] = rw.g[i]
			}
		}
		matrix[rw.p.Key] = values
	}
	return catalog, matrix, index, byRole
}

// Grants — права роли для сессии сотрудника (auth.Staff.Grants): без черновых строк и без отказов
// (нет ключа — GrantDeny). Копия: вызывающий хранит её у себя, чужие правки её не трогают (P12).
// Незнакомая роль — пустая карта.
func Grants(r Role) map[string]auth.Grant {
	if g, ok := grants[r]; ok {
		return maps.Clone(g)
	}
	return map[string]auth.Grant{}
}

// Lookup — право каталога по ключу, включая черновые.
func Lookup(key string) (Permission, bool) {
	p, ok := byKey[key]
	return p, ok
}
