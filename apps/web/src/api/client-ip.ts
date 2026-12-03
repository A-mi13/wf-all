// IP гостя для заголовка X-WF-Client-IP (спека players §8.1, спека бэкенда §8.4). Next не видит адрес
// соединения, а X-Forwarded-For подделывает клиент — поэтому адрес берётся только из заголовка, который ставит
// CDN и затирает присланный клиентом (WEB_CLIENT_IP_HEADER, на стенде CF-Connecting-IP). Правила — те же, что у
// peer.fromCDN в API (backend/internal/platform/peer): ровно одна строка с голым IP без зоны, не частный, не
// петля, не нулевой, не multicast/link-local; IPv4-mapped разворачивается в IPv4. Иначе null — заголовок
// X-WF-Client-IP не ставится, и API считает лимит по адресу веба. X-Forwarded-For не читается никогда.
import { isIPv6 } from 'node:net';

const FORWARDED = 'x-forwarded-for';

export function clientIp(
  h: Headers,
  headerName: string | undefined = process.env.WEB_CLIENT_IP_HEADER,
): string | null {
  const name = headerName?.trim().toLowerCase();
  if (!name || name === FORWARDED) return null;
  // Headers склеивает повторы заголовка через «, » — такая строка не разбирается как IP, и «ровно одна
  // строка» выполняется разбором
  const raw = h.get(name);
  if (raw === null) return null;
  return publicAddr(raw.trim());
}

function publicAddr(s: string): string | null {
  const v4 = parseIPv4(s);
  if (v4) return globalV4(v4) ? s : null;
  if (s.includes('%') || !isIPv6(s)) return null;
  const b = parseIPv6(s);
  if (!b) return null;
  // IPv4-mapped (::ffff:a.b.c.d) — как netip.Addr.Unmap
  if (b.slice(0, 10).every((x) => x === 0) && b[10] === 0xff && b[11] === 0xff) {
    const mapped = b.slice(12);
    return globalV4(mapped) ? mapped.join('.') : null;
  }
  return globalV6(b) ? s.toLowerCase() : null;
}

// Строгий IPv4 как netip.ParseAddr: четыре десятичных октета 0–255 без ведущих нулей.
function parseIPv4(s: string): number[] | null {
  const parts = s.split('.');
  if (parts.length !== 4) return null;
  const out: number[] = [];
  for (const p of parts) {
    if (!/^\d{1,3}$/.test(p) || (p.length > 1 && p[0] === '0')) return null;
    const n = Number(p);
    if (n > 255) return null;
    out.push(n);
  }
  return out;
}

// 16 байт IPv6 (строка уже прошла isIPv6, без зоны); хвост a.b.c.d — последние 4 байта.
function parseIPv6(s: string): number[] | null {
  let tail: number[] = [];
  let str = s;
  const lastColon = s.lastIndexOf(':');
  if (s.slice(lastColon + 1).includes('.')) {
    const v4 = parseIPv4(s.slice(lastColon + 1));
    if (!v4) return null;
    tail = v4;
    str = s.slice(0, lastColon + 1) + '0:0';
  }
  const [head, rest] = str.split('::');
  const groups = (x: string | undefined) => (x ? x.split(':') : []);
  const hi = groups(head);
  const lo = rest === undefined ? [] : groups(rest);
  const fill = rest === undefined ? 0 : 8 - hi.length - lo.length;
  const all = [...hi, ...Array<string>(fill).fill('0'), ...lo];
  if (all.length !== 8) return null;
  const bytes = all.flatMap((g) => {
    const n = parseInt(g, 16);
    return [n >> 8, n & 0xff];
  });
  if (tail.length) bytes.splice(12, 4, ...tail);
  return bytes;
}

// netip.Addr.IsGlobalUnicast && !IsPrivate для IPv4.
function globalV4(ip: number[]): boolean {
  const [a = 0, b = 0] = ip;
  if (isZero(ip) || ip.every((x) => x === 255)) return false; // нулевой, broadcast
  if (a === 127) return false; // петля
  if (a >= 224 && a <= 239) return false; // multicast
  if (a === 169 && b === 254) return false; // link-local
  if (a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168)) return false; // частные
  return true;
}

// netip.Addr.IsGlobalUnicast && !IsPrivate для IPv6.
function globalV6(b: number[]): boolean {
  if (isZero(b)) return false; // ::
  if (b.slice(0, 15).every((x) => x === 0) && b[15] === 1) return false; // ::1
  const [b0 = 0, b1 = 0] = b;
  if (b0 === 0xff) return false; // multicast ff00::/8
  if (b0 === 0xfe && (b1 & 0xc0) === 0x80) return false; // link-local fe80::/10
  if ((b0 & 0xfe) === 0xfc) return false; // частные fc00::/7
  return true;
}

function isZero(b: number[]): boolean {
  return b.every((x) => x === 0);
}
