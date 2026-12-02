// Какие символы реально есть в загруженных шрифтах превью (ревью Task 9, раунд 2). next/og для символа, которого
// нет в переданных шрифтах, сам запрашивает fonts.googleapis.com с этим текстом (ник — ПД уходит третьему лицу), а
// при сбое сети пишет текст в stderr; эмодзи он догружает с CDN. Поэтому в картинку попадает только текст, все
// кодовые точки которого есть в cmap загруженных файлов. Диапазоны unicode-range подмножеств @fontsource для этого
// не годятся: они шире реальных глифов (например, в latin-ext Manrope нет Ĕ, Ŏ, ſ — проверено разбором cmap).
import { inflateSync } from 'node:zlib';

// Кодовые точки с глифом в файле WOFF 1.0 (таблица cmap, форматы 4 и 12 — других в файлах @fontsource нет).
export function woffCodepoints(woff: Buffer): Set<number> {
  if (woff.toString('latin1', 0, 4) !== 'wOFF') throw new Error('glyphs: не WOFF 1.0');
  const cmap = woffTable(woff, 'cmap');
  const set = new Set<number>();
  const subtables = cmap.readUInt16BE(2);
  for (let i = 0; i < subtables; i++) {
    const off = cmap.readUInt32BE(4 + i * 8 + 4);
    const format = cmap.readUInt16BE(off);
    if (format === 4) readFormat4(cmap, off, set);
    else if (format === 12) readFormat12(cmap, off, set);
  }
  return set;
}

// Весь текст (каждая кодовая точка) — в наборе; пустой текст рисовать незачем.
export function covered(text: string, glyphs: ReadonlySet<number>): boolean {
  if (text === '') return false;
  for (const ch of text) {
    if (!glyphs.has(ch.codePointAt(0)!)) return false;
  }
  return true;
}

function woffTable(woff: Buffer, tag: string): Buffer {
  const tables = woff.readUInt16BE(12);
  for (let i = 0; i < tables; i++) {
    const dir = 44 + i * 20;
    if (woff.toString('latin1', dir, dir + 4) !== tag) continue;
    const offset = woff.readUInt32BE(dir + 4);
    const compLength = woff.readUInt32BE(dir + 8);
    const origLength = woff.readUInt32BE(dir + 12);
    const data = woff.subarray(offset, offset + compLength);
    return compLength < origLength ? inflateSync(data) : data;
  }
  throw new Error(`glyphs: нет таблицы ${tag}`);
}

function readFormat4(t: Buffer, off: number, set: Set<number>) {
  const segX2 = t.readUInt16BE(off + 6);
  const ends = off + 14;
  const starts = ends + segX2 + 2;
  const deltas = starts + segX2;
  const rangeOffsets = deltas + segX2;
  for (let s = 0; s < segX2 / 2; s++) {
    const end = t.readUInt16BE(ends + 2 * s);
    const start = t.readUInt16BE(starts + 2 * s);
    const delta = t.readInt16BE(deltas + 2 * s);
    const rangeOffset = t.readUInt16BE(rangeOffsets + 2 * s);
    for (let c = start; c <= end && c !== 0xffff; c++) {
      let glyph: number;
      if (rangeOffset === 0) glyph = (c + delta) & 0xffff;
      else {
        glyph = t.readUInt16BE(rangeOffsets + 2 * s + rangeOffset + 2 * (c - start));
        if (glyph !== 0) glyph = (glyph + delta) & 0xffff;
      }
      if (glyph !== 0) set.add(c);
    }
  }
}

function readFormat12(t: Buffer, off: number, set: Set<number>) {
  const groups = t.readUInt32BE(off + 12);
  for (let g = 0; g < groups; g++) {
    const base = off + 16 + g * 12;
    const start = t.readUInt32BE(base);
    const end = t.readUInt32BE(base + 4);
    const startGlyph = t.readUInt32BE(base + 8);
    for (let c = start; c <= end; c++) if (startGlyph + (c - start) !== 0) set.add(c);
  }
}
