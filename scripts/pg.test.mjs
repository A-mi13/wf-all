// scripts/pg.sh: уборка тестовых баз pgtestdb (шаблон testdb_tpl_<хэш> на каждую версию миграций, клоны _inst_
// упавших тестов — к 09.12.2026 их набралось 269 / 6 ГБ). Вместо бинарников кластера — фальшивые pg_ctl и psql
// (WF_PG_BIN), которые пишут вызовы и stdin в журнал. Скрипт только для Windows (Git Bash) — на других ОС пропуск.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';

const SCRIPT = path.join(import.meta.dirname, 'pg.sh');
const skip = process.platform !== 'win32' && 'pg.sh — только Windows';
let dir;
let log;

before(() => {
  dir = mkdtempSync(path.join(tmpdir(), 'wf-pg-'));
  log = path.join(dir, 'calls.log');
  // FAKE_PG_RUNNING=1 — кластер уже запущен (status → 0), иначе status → 3, как у pg_ctl
  writeFileSync(
    path.join(dir, 'pg_ctl'),
    [
      '#!/usr/bin/env bash',
      'printf "pg_ctl %s\\n" "$*" >> "$FAKE_PG_LOG"',
      'for a in "$@"; do [ "$a" = status ] && { [ "${FAKE_PG_RUNNING:-}" = 1 ] && exit 0 || exit 3; }; done',
      'exit 0',
      '',
    ].join('\n'),
    { mode: 0o755 },
  );
  writeFileSync(
    path.join(dir, 'psql'),
    [
      '#!/usr/bin/env bash',
      'printf "psql %s\\n" "$*" >> "$FAKE_PG_LOG"',
      // stdin — только если он не терминал и не пуст (\\gexec уборки приходит через него)
      '[ -t 0 ] || { s=$(cat); [ -n "$s" ] && printf "stdin<<%s>>\\n" "$s" >> "$FAKE_PG_LOG"; }',
      'exit 0',
      '',
    ].join('\n'),
    { mode: 0o755 },
  );
});

after(() => rmSync(dir, { recursive: true, force: true }));

function run(args, env = {}) {
  rmSync(log, { force: true });
  const r = spawnSync('bash', [SCRIPT, ...args], {
    encoding: 'utf8',
    timeout: 20_000, // настоящий pg_ctl start держит вывод открытым — не ждать вечно
    env: { ...process.env, WF_PG_BIN: dir, WF_PG_PORT: '15432', FAKE_PG_LOG: log, ...env },
  });
  let calls = '';
  try {
    calls = readFileSync(log, 'utf8');
  } catch {
    // журнала нет — ни одного вызова
  }
  return { ...r, calls };
}

// Уборка: \gexec по всем testdb_tpl_* без подключений — снять признак шаблона и удалить.
function assertPrune(calls) {
  assert.match(calls, /stdin<<[\s\S]*testdb\\_tpl\\_%[\s\S]*\\gexec[\s\S]*>>/);
  assert.match(calls, /IS_TEMPLATE false/);
  assert.match(calls, /DROP DATABASE/);
  assert.match(calls, /pg_stat_activity/);
}

test('start выключенного кластера: запуск, затем уборка тестовых баз', { skip }, () => {
  const r = run(['start']);
  assert.equal(r.status, 0, r.stderr);
  const start = r.calls.indexOf(' start');
  const gexec = r.calls.indexOf('\\gexec');
  assert.ok(start >= 0 && gexec > start, `уборка после запуска:\n${r.calls}`);
  assertPrune(r.calls);
});

test(
  'start запущенного кластера: тестовые базы не трогает (могут идти чужие тесты)',
  { skip },
  () => {
    const r = run(['start'], { FAKE_PG_RUNNING: '1' });
    assert.equal(r.status, 0, r.stderr);
    assert.match(r.stdout, /уже запущен/);
    assert.doesNotMatch(r.calls, /DROP DATABASE|\\gexec/);
  },
);

test('prune: уборка по команде, базы wf и wf_e2e не входят в выборку', { skip }, () => {
  const r = run(['prune'], { FAKE_PG_RUNNING: '1' });
  assert.equal(r.status, 0, r.stderr);
  assertPrune(r.calls);
  assert.doesNotMatch(r.calls, /'wf'|wf_e2e/);
});
