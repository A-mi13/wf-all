// Package players — игровой профиль игрока: поля «Кто ты на поле», видимость карточки и согласие на распространение,
// карточки для своих, «по делу» и гостей, очистка свободного текста сотрудником (спека
// docs/superpowers/specs/2026-12-01-players-design.md). Корневой пакет — API модуля для других модулей; в Task 1 плана
// players (контракт до кода) в нём только коды ошибок (codes.go), сервис и порты добавляют следующие задачи.
//
// Ручки: публичные — internal/players/httpapi (встроены в internal/httpapi/public.Server), админские —
// internal/players/admin (встроены в internal/httpapi/admin.Server); нулевые хендлеры отвечают 501 на каждую операцию,
// пока этап плана её не реализует (pendingPlayers стражей TestNoStubOperations).
package players
