// Окружение e2e карточки игрока: общее для конфига (webServer) и теста (проверки заголовков и лога).
import { fileURLToPath } from 'node:url';
import { MOCK_API } from './mock-api';

export const CARD_PORT = 3190;
export const CARD_ORIGIN = `http://127.0.0.1:${CARD_PORT}`;
// та же сборка без WEB_PUBLIC_ORIGIN — проверка «без origin веба og:image нет, а не localhost»
export const BARE_PORT = 3192;
export const BARE_ORIGIN = `http://127.0.0.1:${BARE_PORT}`;
// вывод `next start` (e2e/next-prod.ts) — в каталоге сборки prod-card
export const CARD_LOG = fileURLToPath(new URL('../.next/e2e-card/next-start.log', import.meta.url));

// Тестовые значения, не секреты: секрет BFF — 40 символов (у API минимум 32)
export const BFF_SECRET = 'e2e-card-bff-secret-0123456789abcdefghij';
export const CDN_HEADER = 'CF-Connecting-IP';
export const IOS_APP_ID = 'ABCDE12345.app.wf.e2e';

export const CARD_ENV: Record<string, string> = {
  WF_API_ORIGIN: MOCK_API,
  WF_NEXT_DIST_DIR: '.next/e2e-card',
  WF_NEXT_SKIP_TYPECHECK: '1',
  WEB_BFF_SECRET: BFF_SECRET,
  WEB_CLIENT_IP_HEADER: CDN_HEADER,
  WEB_IOS_APP_IDS: IOS_APP_ID,
  WEB_PUBLIC_ORIGIN: CARD_ORIGIN,
};
