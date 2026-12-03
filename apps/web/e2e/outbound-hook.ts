// Страж e2e prod-card «сервер веба не ходит в сеть, кроме API» (ревью Task 9, раунд 2: next/og догружал шрифты из
// Google Fonts с ником в адресе). Подключается к `next start` через NODE_OPTIONS=--import (до загрузки Next, поэтому
// Next оборачивает уже этот fetch): любой исходящий запрос не к разрешённому хосту записывается в файл
// (WF_E2E_OUTBOUND_LOG) и обрывается — в сеть ничего не уходит. Тест читает файл: только метки загрузки — запросов не было.
import { appendFileSync, mkdirSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import { syncBuiltinESMExports } from 'node:module';
import { basename, dirname } from 'node:path';

const logPath = process.env.WF_E2E_OUTBOUND_LOG;
const allowed = new Set((process.env.WF_E2E_OUTBOUND_ALLOW ?? '').split(',').filter(Boolean));

// Положительный контроль (ревью Task 9 m5): метка загрузки хука с именем процесса — у `next start` это
// «next start». Без метки пустой журнал ничего не доказывает. Метку обёртки e2e/next-prod.ts стирает сборка.
// Строка та же, что OUTBOUND_HOOK_MARK в card-env.ts (хук ничего не импортирует: грузится в каждый процесс Next).
const HOOK_MARK = '# outbound-hook: ';
if (logPath) {
  mkdirSync(dirname(logPath), { recursive: true });
  appendFileSync(
    logPath,
    `${HOOK_MARK}${basename(process.argv[1] ?? '')} ${process.argv[2] ?? ''}\n`,
  );
}

function blocked(url: URL): boolean {
  // data:/file: — не сеть (next/og читает так свой wasm)
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return false;
  if (allowed.has(url.host)) return false;
  if (logPath) appendFileSync(logPath, `${url.href}\n`);
  return true;
}

const realFetch = globalThis.fetch;
globalThis.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
  const url = new URL(input instanceof Request ? input.url : String(input));
  if (blocked(url)) throw new TypeError('e2e: исходящий запрос сервера веба запрещён');
  return realFetch(input, init);
};

// http(s).request/get — на случай клиента без fetch
for (const [mod, scheme] of [
  [http, 'http:'],
  [https, 'https:'],
] as const) {
  for (const name of ['request', 'get'] as const) {
    const real = mod[name] as (...args: unknown[]) => http.ClientRequest;
    (mod as unknown as Record<string, unknown>)[name] = (...args: unknown[]) => {
      const first = args[0];
      const url =
        first instanceof URL
          ? first
          : typeof first === 'string'
            ? new URL(first)
            : new URL(
                `${scheme}//${(first as http.RequestOptions).hostname ?? (first as http.RequestOptions).host ?? 'localhost'}${
                  (first as http.RequestOptions).port
                    ? `:${(first as http.RequestOptions).port}`
                    : ''
                }${(first as http.RequestOptions).path ?? '/'}`,
              );
      if (blocked(url)) throw new Error('e2e: исходящий запрос сервера веба запрещён');
      return real(...args);
    };
  }
}
syncBuiltinESMExports();
