// Страж e2e prod-card «сервер веба не ходит в сеть, кроме API» (ревью Task 9, раунд 2: next/og догружал шрифты из
// Google Fonts с ником в адресе). Подключается к `next start` через NODE_OPTIONS=--import (до загрузки Next, поэтому
// Next оборачивает уже этот fetch): любой исходящий запрос не к разрешённому хосту записывается в файл
// (WF_E2E_OUTBOUND_LOG) и обрывается — в сеть ничего не уходит. Тест читает файл: пустой — запросов не было.
import { appendFileSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import { syncBuiltinESMExports } from 'node:module';

const logPath = process.env.WF_E2E_OUTBOUND_LOG;
const allowed = new Set((process.env.WF_E2E_OUTBOUND_ALLOW ?? '').split(',').filter(Boolean));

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
