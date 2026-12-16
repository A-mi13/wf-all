import type { createOpenApiHttp } from 'openapi-msw';
import type { paths } from '../api/gen/admin';

type Http = ReturnType<typeof createOpenApiHttp<paths>>;

// Общие ответы, нужные на любом разделе (план UF1a.1, m2): ими начинаются оба сервера моков —
// тестовый (src/test/server.ts, msw/node) и браузерный режима shots (src/shots/server.ts). Счётчик
// «Подтверждений» в каркасе (Task 15) опрашивает GET /v1/approvals на любом разделе — по умолчанию
// входящих нет. Так же счётчик «Капитаны» (I-4) — GET /v1/identity/captain-applications (ожидающих нет; у сотрудника
// с правом чтения заявок) и счётчик «Площадки» — GET /v1/pitches/queue; таблица «Команд» — GET /v1/teams (пусто),
// запросы капитанства — GET /v1/captaincy-claims (пусто). Тест
// раздела ставит свой (server.use важнее).
export function defaultHandlers(http: Http) {
  return [
    http.get('/v1/approvals', ({ response }) =>
      response(200).json({ items: [], next_cursor: null }),
    ),
    http.get('/v1/identity/captain-applications', ({ response }) =>
      response(200).json({ items: [], next_cursor: null }),
    ),
    // счётчик «Площадки» (план pitches Task 11) — у сотрудника с pitches.pitches.read: очередь пуста, хранилище есть
    http.get('/v1/pitches/queue', ({ response }) =>
      response(200).json({ items: [], next_cursor: null, photos_available: true }),
    ),
    // таблица «Команд» (план teams 1, Task 11): команд нет — раздел без своего мока не роняет тест и снимок
    http.get('/v1/teams', ({ response }) => response(200).json({ items: [], next_cursor: null })),
    // запросы капитанства (план teams 2, Task 10): карточка команды спрашивает открытый запрос — по умолчанию его нет
    http.get('/v1/captaincy-claims', ({ response }) =>
      response(200).json({ items: [], next_cursor: null }),
    ),
  ];
}
