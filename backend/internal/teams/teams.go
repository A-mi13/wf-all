// Package teams — команды дворового футбола (спека docs/superpowers/specs/2026-12-09-teams-design.md; планы
// docs/superpowers/plans/2026-12-09-teams-1-core.md — ядро, и план teams-2 — капитанство). Корневой пакет — API модуля:
// коды ошибок и ошибки-значения (codes.go); сервис игрока (Service) и админский (AdminService), события, порты для
// identity (teams.city_captaincy) и players (teams.related) добавляют задачи плана teams 1 (Task 5–10). Правила и
// константы домена — internal/domain, сценарии — internal/app, SQL — queries/ → internal/store/teamsdb.
//
// Ручки: публичные — internal/teams/httpapi (встроены в internal/httpapi/public.Server), админские —
// internal/teams/admin (встроены в internal/httpapi/admin.Server). Все операции контракта реализованы (страж
// TestNoStubOperations в internal/httpapi/{public,admin}); нулевые хендлеры отвечают 501 http.not_implemented.
package teams
