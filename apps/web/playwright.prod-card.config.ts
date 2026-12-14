import { defineConfig } from '@playwright/test';
import { createRequire } from 'node:module';
import { BARE_ORIGIN, BARE_PORT, CARD_ENV, CARD_LOG, CARD_ORIGIN, CARD_PORT } from './e2e/card-env';
import { MOCK_API } from './e2e/mock-api';

// e2e карточки игрока /p/[nickname] (план players, Task 9) — на собранном Next (`next build && next start`):
// кэш данных и заголовки ответа есть только в проде, на `next dev` стражи отзыва были бы вакуумны (ревью
// плана I5). API — мок (e2e/mock-api.ts, R9). webServer задаётся на конфиг, а не на проект — поэтому
// отдельный конфиг; запуск — вторым шагом `./task web:e2e`.
//
// Порты свои (3190 — Next, 3191 — мок, 3192 — та же сборка без WEB_PUBLIC_ORIGIN) и уже занятый порт — ошибка (reuseExistingServer: false): чужой
// сервер на порту ходил бы в другой API. Сборка — в .next/e2e-card (WF_NEXT_DIST_DIR): rewrites фиксируются
// при сборке, общая .next не должна остаться с адресом мока.
const ci = Boolean(process.env.CI);
const nextBin = createRequire(import.meta.url).resolve('next/dist/bin/next');

export default defineConfig({
  testDir: './e2e',
  // приглашение в команду /t (план teams 1, Task 12) — на той же сборке и том же моке
  testMatch: ['player-card.spec.ts', 'team-invite.spec.ts'],
  // сценарии меняют общий мок — по одному и по порядку
  workers: 1,
  fullyParallel: false,
  retries: 0,
  forbidOnly: ci,
  reporter: [['list']],
  globalTimeout: ci ? 10 * 60_000 : 0,
  use: { baseURL: CARD_ORIGIN },
  webServer: [
    {
      command: 'node e2e/mock-api.ts',
      url: `${MOCK_API}/readyz`,
      reuseExistingServer: false,
      timeout: 30_000,
    },
    {
      command: 'node e2e/next-prod.ts',
      url: `${CARD_ORIGIN}/`,
      env: { ...CARD_ENV, NEXT_PORT: String(CARD_PORT), NEXT_LOG: CARD_LOG },
      reuseExistingServer: false,
      // сборка на загруженной машине идёт минутами
      timeout: 600_000,
    },
    {
      // стартует после сборки выше (webServer — по очереди); пустая строка, а не отсутствие: .env.local не подставит
      command: `node "${nextBin}" start --hostname 127.0.0.1 --port ${BARE_PORT}`,
      url: `${BARE_ORIGIN}/`,
      env: { ...CARD_ENV, WEB_PUBLIC_ORIGIN: '' },
      reuseExistingServer: false,
      timeout: 60_000,
    },
  ],
});
