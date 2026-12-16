import { describe, expect, test } from 'vitest';
import type { TeamInvitePreview } from '../../../api/server';
import { ageLabel, inviteCode, inviteFromHash, inviteView, unexpected } from './invite';

const CODE = 'Qm9vdHN0cmFwLWNvZGUtMQ';

describe('inviteFromHash — код из фрагмента адреса', () => {
  test.each([
    ['фрагмента нет', ''],
    ['пустой фрагмент', '#'],
    ['другие параметры без invite', '#utm_source=chat&x=1'],
    ['фрагмент — не параметры', '#top'],
  ])('%s — без кода', (_n, hash) => {
    expect(inviteFromHash(hash)).toEqual({ kind: 'none' });
  });

  test.each([
    ['#invite=<22 знака>', `#invite=${CODE}`],
    ['все знаки алфавита', '#invite=AZaz09_-AZaz09_-AZaz09'],
    ['лишние параметры фрагмента вокруг', `#utm_source=chat&invite=${CODE}&x=1`],
  ])('%s — код', (_n, hash) => {
    expect(inviteFromHash(hash)).toEqual({ kind: 'code', code: hash.match(/invite=([^&]*)/)![1] });
  });

  test.each([
    ['#invite= пусто', '#invite='],
    ['#invite без значения', '#invite'],
    ['21 знак', `#invite=${CODE.slice(1)}`],
    ['23 знака', `#invite=${CODE}A`],
    ['паддинг', `#invite=${CODE.slice(2)}==`],
    ['обычный base64: + (в параметрах — пробел)', `#invite=${CODE.slice(1)}+`],
    ['обычный base64: %2B', `#invite=${CODE.slice(1)}%2B`],
    ['обычный base64: /', `#invite=${CODE.slice(1)}/`],
    ['кириллица', `#invite=${CODE.slice(1)}я`],
    ['символ вне BMP — 22 позиции UTF-16 не в счёт', `#invite=${CODE.slice(2)}𝔸`],
    ['перевод строки в конце (%0A)', `#invite=${CODE}%0A`],
    ['повтор параметра', `#invite=${CODE}&invite=${CODE}`],
  ])('%s — недействительна', (_n, hash) => {
    expect(inviteFromHash(hash)).toEqual({ kind: 'invalid' });
  });
});

describe('inviteCode — код из тела запроса обработчика', () => {
  test('годная строка — код', () => {
    expect(inviteCode(CODE)).toBe(CODE);
  });

  test.each([
    ['не строка: число', 42],
    ['null', null],
    ['undefined', undefined],
    ['массив', [CODE]],
    ['объект', { code: CODE }],
    ['пусто', ''],
    ['21 знак', CODE.slice(1)],
    ['23 знака', `${CODE}A`],
    ['перевод строки в конце', `${CODE}\n`],
  ])('%s — нет кода', (_n, raw) => {
    expect(inviteCode(raw)).toBeNull();
  });
});

const preview: TeamInvitePreview = {
  team: {
    name: 'Быки',
    display_name: 'Быки Ставрополь',
    city_name: 'Ставрополь',
    primary_format: '7x7',
    active_count: 9,
    min_age: 18,
    max_age: null,
  },
  mode: 'request',
  valid: true,
};

describe('inviteView — разбор ответа превью', () => {
  test('200 — команда только из полей превью и режим', () => {
    expect(inviteView({ ok: true, preview })).toEqual({
      kind: 'preview',
      team: {
        name: 'Быки',
        city_name: 'Ставрополь',
        primary_format: '7x7',
        active_count: 9,
        min_age: 18,
        max_age: null,
      },
      mode: 'request',
    });
  });

  test('лишние поля ответа (люди) не доходят до страницы', () => {
    const withPeople = {
      ...preview,
      team: { ...preview.team, captain: { nickname: 'kosta_10' } },
      members: [{ nickname: 'kosta_10' }],
    } as TeamInvitePreview;
    const view = inviteView({ ok: true, preview: withPeople });
    expect(JSON.stringify(view)).not.toContain('kosta_10');
  });

  test('неизвестный режим (открытое перечисление) — без режима', () => {
    const view = inviteView({
      ok: true,
      preview: { ...preview, mode: 'invite_only' as TeamInvitePreview['mode'] },
    });
    expect(view).toMatchObject({ kind: 'preview', mode: null });
  });

  test('200 с valid: false — недействительна', () => {
    expect(inviteView({ ok: true, preview: { ...preview, valid: false } })).toEqual({
      kind: 'invalid',
    });
  });

  test('404 teams.invite_invalid — недействительна', () => {
    expect(inviteView({ ok: false, status: 404, code: 'teams.invite_invalid' })).toEqual({
      kind: 'invalid',
    });
  });

  test.each([
    ['404 с другим кодом', 404, 'http.not_found'],
    ['404 без кода', 404, undefined],
    ['400 validation.failed', 400, 'validation.failed'],
    ['429', 429, 'rate_limited'],
    ['500', 500, 'internal'],
  ])('%s — сбой', (_n, status, code) => {
    expect(inviteView({ ok: false, status, code })).toEqual({ kind: 'error', status });
  });
});

describe('ageLabel — пороги', () => {
  test.each([
    [null, null, { key: 'ageAny' }],
    [18, null, { key: 'ageFrom', min: 18 }],
    [null, 35, { key: 'ageTo', max: 35 }],
    [18, 35, { key: 'ageRange', min: 18, max: 35 }],
    [0, 0, { key: 'ageRange', min: 0, max: 0 }],
  ])('%s–%s', (min, max, want) => {
    expect(ageLabel(min, max)).toEqual(want);
  });
});

test('текст сбоя — со статусом, без кода', () => {
  expect(unexpected(500).message).toBe('teams: превью приглашения — ответ API 500');
});
