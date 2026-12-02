// webServer конфига prod-card: `next build && next start` собранной сборки (на `next dev` кэша данных нет —
// страж «после отзыва сразу 404» был бы вакуумен, ревью плана I5). Вывод `next start` дублируется в файл
// (NEXT_LOG): e2e проверяет, что в логах веба нет ника и IP гостя. Next — напрямую через node, без обёртки
// pnpm: она не передаёт сигнал остановки.
import { spawn, spawnSync } from 'node:child_process';
import { createWriteStream, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname } from 'node:path';

const next = createRequire(import.meta.url).resolve('next/dist/bin/next');
const port = process.env.NEXT_PORT;
const logPath = process.env.NEXT_LOG;
if (!port || !logPath) throw new Error('next-prod: нужны NEXT_PORT и NEXT_LOG');

// next build переписывает next-env.d.ts под свой distDir (.next/e2e-card) — после сборки файл возвращается,
// чтобы прогон e2e не оставлял правку в рабочем дереве
const nextEnv = new URL('../next-env.d.ts', import.meta.url);
const nextEnvBefore = readFileSync(nextEnv);
// сборка — без хука сети из NODE_OPTIONS (он нужен только серверу, e2e/outbound-hook.ts)
const buildEnv = { ...process.env };
delete buildEnv.NODE_OPTIONS;
const build = spawnSync(process.execPath, [next, 'build'], { stdio: 'inherit', env: buildEnv });
writeFileSync(nextEnv, nextEnvBefore);
if (build.status !== 0) process.exit(build.status ?? 1);

mkdirSync(dirname(logPath), { recursive: true });
const log = createWriteStream(logPath);
const server = spawn(process.execPath, [next, 'start', '--hostname', '127.0.0.1', '--port', port], {
  stdio: ['ignore', 'pipe', 'pipe'],
});
for (const [from, to] of [
  [server.stdout, process.stdout],
  [server.stderr, process.stderr],
] as const) {
  from.on('data', (chunk: Buffer) => {
    to.write(chunk);
    log.write(chunk);
  });
}
server.on('exit', (code) => process.exit(code ?? 0));
for (const sig of ['SIGINT', 'SIGTERM'] as const) process.on(sig, () => server.kill(sig));
