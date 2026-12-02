// Покрытие текста превью загруженными шрифтами (ревью Task 9, раунд 2): символ вне шрифтов next/og догружает из
// Google Fonts, отправляя туда текст (ник — ПД). Проверяется на настоящих файлах fonts/.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { withFallback } from '@wf/i18n';
import { describe, expect, test } from 'vitest';
import en from '../../../../messages/en.json';
import ru from '../../../../messages/ru.json';
import { covered, woffCodepoints } from './glyphs';

const FONTS = join(__dirname, 'fonts');
const SUBSETS = ['latin', 'latin-ext', 'cyrillic', 'cyrillic-ext'];

function coverage(file: string, weight: number): Set<number> {
  const all = new Set<number>();
  for (const sub of SUBSETS) {
    for (const c of woffCodepoints(
      readFileSync(join(FONTS, `${file}-${sub}-${weight}-normal.woff`)),
    ))
      all.add(c);
  }
  return all;
}

const faces = {
  'Oswald 600': coverage('oswald', 600),
  'Manrope 500': coverage('manrope', 500),
  'Manrope 700': coverage('manrope', 700),
};

describe('covered — текст целиком в загруженных шрифтах', () => {
  describe.each(Object.entries(faces))('%s', (_face, set) => {
    test.each([
      ['латиница', 'Kosta_10'],
      ['кириллица', 'Костя Петров'],
      ['ё', 'Ёжик_ёлка'],
      ['_ . -', 'a_b.c-d'],
      ['цифры', '0123456789'],
      ['ß и ł (latin-ext)', 'Straße Łódź'],
      ['пробел', ' '],
    ])('%s — покрыто', (_n, text) => {
      expect(covered(text, set)).toBe(true);
    });

    test.each([
      ['греческий', 'Αλέξανδρος'],
      ['иероглифы', '李小龙'],
      ['эмодзи', 'kosta⚽'],
      ['эмодзи-последовательность', 'kosta👍🏽'],
      ['символ из диапазона unicode-range latin-ext без глифа', 'ƀ'],
    ])('%s — не покрыто', (_n, text) => {
      expect(covered(text, set)).toBe(false);
    });
  });

  test('пустая строка — нечего рисовать, не покрыто', () => {
    expect(covered('', faces['Oswald 600'])).toBe(false);
  });
});

describe('подписи превью из локалей покрыты шрифтами, которыми их рисует превью', () => {
  const locales = { ru, en: withFallback(ru, en) as typeof ru };
  test.each(Object.entries(locales))('%s', (_l, m) => {
    const manrope = [
      ...Object.values(m.player.position),
      ...Object.values(m.player.skill),
      m.player.separator,
    ];
    for (const s of manrope) {
      expect(covered(s, faces['Manrope 500']), s).toBe(true);
      expect(covered(s, faces['Manrope 700']), s).toBe(true);
    }
    expect(covered(m.app.title, faces['Oswald 600']), m.app.title).toBe(true);
  });
});
