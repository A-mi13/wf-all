// Package pitches — справочник полей (площадок) города: капитан добавляет поле, модератор публикует, отклоняет,
// правит, закрывает и сливает дубли; предложения правок опубликованного поля, фото с пост-модерацией и жалобами
// (спека docs/superpowers/specs/2026-12-03-pitches-design.md). Корневой пакет — API модуля: коды и ошибки-значения
// (codes.go); сервисы, события, порты и цель файлов добавляют задачи плана pitches. Правила — internal/domain, сырое
// тело частичной правки — internal/rawbody (R3).
//
// Ручки: публичные — internal/pitches/httpapi (встроены в internal/httpapi/public.Server), админские —
// internal/pitches/admin (встроены в internal/httpapi/admin.Server); нулевые хендлеры отвечают 501 на каждую
// операцию, пока задача плана её не реализовала (временные списки pendingPitches, R11; страж TestNoStubOperations).
package pitches
