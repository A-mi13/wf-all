import type { components } from '../../api/gen/admin';

type Pitch = components['schemas']['AdminPitch'];
type Row = components['schemas']['PitchEditRow'];
type Photo = components['schemas']['AdminPitchPhoto'];

// Чистые правила решений «Площадок» (план pitches Task 12) — отдельно от компонентов (react-refresh): кандидат слияния,
// цена ↔ минорные единицы, название для подтверждения слияния, строки предложения, граница жалоб.

// Ближайшее похожее, с которым можно слить (основное — только опубликованное, §3.10 п. 2); иначе — ближайшее
// живое. Похожие — ближние первыми (как отдал сервер).
export function mergeCandidate(pitch: Pitch) {
  return (
    pitch.similar.find((s) => s.status === 'published') ??
    pitch.similar.find((s) => s.status === 'pending')
  );
}

// Картинка фото, которую карточка показывает модератору: только обработанное (ready) с адресом варианта; иначе —
// заглушка «Фото обрабатывается». Один предикат для миниатюры и для photo_ids решений (публикация, «Оставить все»):
// отмечается просмотренным только показанное (спека pitches §3.5.1, Р33), необработанное ждёт следующего захода.
export function shownPhotoUrl(photo: Photo): string | undefined {
  if (photo.image.state !== 'ready') return undefined;
  return photo.image.variants.thumb?.url ?? photo.image.variants.full?.url;
}

// Цена: минорные единицы ↔ десятичная строка без float (экспонента валюты из geo/currencies.ts).
export function minorToMajor(minor: number, exponent: number): string {
  if (exponent === 0) return String(minor);
  const s = String(minor).padStart(exponent + 1, '0');
  return `${s.slice(0, -exponent)}.${s.slice(-exponent)}`;
}

export function majorToMinor(text: string, exponent: number): number | undefined {
  const m = new RegExp(`^(\\d+)(?:[.,](\\d{0,${exponent}}))?$`).exec(text.trim());
  if (!m || (exponent === 0 && /[.,]/.test(text))) return undefined;
  const n = Number(`${m[1]}${(m[2] ?? '').padEnd(exponent, '0')}`);
  return Number.isSafeInteger(n) ? n : undefined;
}

// Название для подтверждения слияния — как normalize_text сервера, насколько это видно клиенту (R8): NFKC, без
// регистра, ё = е, только буквы и цифры. Сервер сверяет сам (латинские двойники и прочее — его правило): клиент лишь не
// отправляет заведомо несовпавшее.
export function normalizeName(s: string): string {
  return s
    .normalize('NFKC')
    .toLowerCase()
    .replaceAll('ё', 'е')
    .replace(/[^\p{L}\p{N}]/gu, '');
}

// Значения строки совпали (сервер такие не отдаёт, §3.4 п. 3; клиент скрывает их и сам): форматы — как набор.
const same = (a: unknown, b: unknown) => {
  if (Array.isArray(a) && Array.isArray(b))
    return a.length === b.length && a.every((x) => b.includes(x));
  return JSON.stringify(a) === JSON.stringify(b);
};

// Строки, которые ещё отличаются от карточки.
export function changedRows(rows: readonly Row[]): Row[] {
  return rows.filter((r) => !same(r.current, r.proposed));
}

// Момент времени RFC 3339 без потери долей секунды: секунды с поясом — Date.parse, доля — цифрами до наносекунд
// (timestamptz сервера — микросекунды; Date хранит миллисекунды и склеил бы две жалобы одной миллисекунды).
function instant(s: string): [number, string] | undefined {
  const m = /^(.+T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/i.exec(s);
  const secs = m ? Date.parse(`${m[1]}${m[3]}`) : NaN;
  return m && !Number.isNaN(secs) ? [secs, (m[2] ?? '').padEnd(9, '0')] : undefined;
}

// reported_until для dismissPitchPhotoReports (спека pitches §3.5.2): created_at самой новой из показанных жалоб —
// исходной строкой ответа (не через Date: граница отрезала бы показанную жалобу). Нечитаемое время пропускается;
// показанных нет — undefined.
export function newestReport(items: readonly { created_at: string }[]): string | undefined {
  let best: { at: string; key: [number, string] } | undefined;
  for (const r of items) {
    const key = instant(r.created_at);
    if (!key) continue;
    if (!best || key[0] > best.key[0] || (key[0] === best.key[0] && key[1] > best.key[1]))
      best = { at: r.created_at, key };
  }
  return best?.at;
}
