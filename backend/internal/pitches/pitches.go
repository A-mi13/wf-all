// Package pitches — справочник полей (площадок) города: капитан добавляет поле, модератор публикует, отклоняет,
// правит, закрывает и сливает дубли; предложения правок опубликованного поля, фото с пост-модерацией и жалобами
// (спека docs/superpowers/specs/2026-12-03-pitches-design.md). Корневой пакет — API модуля: сервис игрока (service.go:
// New, Deps, типы ответов — псевдонимы internal/app), коды и ошибки-значения (codes.go), события (events.go), порт «по
// делу» PitchAccess (access.go), обувь и тип владельца фото (shoes.go); админские сервисы добавляют задачи плана
// pitches. Сценарии — internal/app (корень собирает их в New, поэтому app корень не импортирует), правила —
// internal/domain, SQL — queries/ → internal/store/pitchesdb, сырое тело частичной правки — internal/rawbody (R3).
// Тестовые порты и посев — pitchestest.
//
// Ручки: публичные — internal/pitches/httpapi (встроены в internal/httpapi/public.Server), админские —
// internal/pitches/admin (встроены в internal/httpapi/admin.Server); нулевые хендлеры отвечают 501 на каждую
// операцию, пока задача плана её не реализовала (временные списки pendingPitches, R11; страж TestNoStubOperations).
package pitches
