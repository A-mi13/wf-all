// Package players — игровой профиль игрока: поля «Кто ты на поле», видимость карточки и согласие на распространение,
// карточки для своих, «по делу» и гостей, очистка свободного текста сотрудником (спека
// docs/superpowers/specs/2026-12-01-players-design.md). Корневой пакет — API модуля: сервис игрока (service.go: New, Deps,
// типы ответов — псевдонимы internal/app), коды и ошибки-значения (codes.go), события (events.go), порт «по делу»
// CardAccess (access.go), условие капитанства ProfileCompleteCheck (captaincy.go). Сценарии — internal/app (корень
// собирает их в New, поэтому app корень не импортирует), правила — internal/domain, SQL — queries/ → internal/store.
//
// Ручки: публичные — internal/players/httpapi (встроены в internal/httpapi/public.Server), админские —
// internal/players/admin (встроены в internal/httpapi/admin.Server); нулевые хендлеры отвечают 501 на каждую операцию,
// пока этап плана её не реализует (pendingPlayers стражей TestNoStubOperations).
package players
