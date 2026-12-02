import { describe, expect, test } from 'vitest';
import { clientIp } from './client-ip';

const CDN = 'CF-Connecting-IP';

function h(init: Record<string, string>) {
  return new Headers(init);
}

describe('clientIp', () => {
  test.each([
    ['публичный IPv4', '203.0.113.7', '203.0.113.7'],
    ['публичный IPv4 с пробелами вокруг', '  198.51.100.20 ', '198.51.100.20'],
    ['публичный IPv6', '2001:db8::1', '2001:db8::1'],
    ['IPv6 в верхнем регистре', '2A00:1450:4010:C0E::65', '2a00:1450:4010:c0e::65'],
    ['IPv4-mapped разворачивается в IPv4', '::ffff:203.0.113.9', '203.0.113.9'],
  ])('%s → адрес', (_name, value, want) => {
    expect(clientIp(h({ [CDN]: value }), CDN)).toBe(want);
  });

  test.each([
    ['частный 10/8', '10.1.2.3'],
    ['частный 172.16/12', '172.20.0.1'],
    ['частный 192.168/16', '192.168.1.10'],
    ['частный IPv6 fc00::/7', 'fd12:3456::1'],
    ['петля IPv4', '127.0.0.1'],
    ['петля IPv6', '::1'],
    ['нулевой IPv4', '0.0.0.0'],
    ['нулевой IPv6', '::'],
    ['multicast IPv4', '224.0.0.1'],
    ['multicast IPv6', 'ff02::1'],
    ['link-local IPv4', '169.254.10.1'],
    ['link-local IPv6', 'fe80::1'],
    ['с зоной', 'fe80::1%eth0'],
    ['публичный с зоной', '2001:db8::1%eth0'],
    ['broadcast', '255.255.255.255'],
    ['IPv4-mapped частный', '::ffff:10.0.0.1'],
    ['два значения через запятую', '203.0.113.7, 198.51.100.1'],
    ['с портом', '203.0.113.7:443'],
    ['IPv6 в скобках', '[2001:db8::1]'],
    ['мусор', 'not-an-ip'],
    ['ведущие нули в октете', '203.000.113.7'],
    ['пустой', ''],
    ['пробелы', '   '],
  ])('%s → null', (_name, value) => {
    expect(clientIp(h({ [CDN]: value }), CDN)).toBeNull();
  });

  test('заголовка CDN нет — null, X-Forwarded-For не читается', () => {
    expect(clientIp(h({ 'X-Forwarded-For': '203.0.113.7' }), CDN)).toBeNull();
  });

  test('имя заголовка CDN не задано — null даже при X-Forwarded-For и заголовке CDN', () => {
    const headers = h({ 'X-Forwarded-For': '203.0.113.7', [CDN]: '198.51.100.20' });
    expect(clientIp(headers, '')).toBeNull();
    expect(clientIp(headers, undefined)).toBeNull();
    expect(clientIp(headers, '   ')).toBeNull();
  });

  test('X-Forwarded-For как имя заголовка CDN не принимается', () => {
    expect(clientIp(h({ 'X-Forwarded-For': '203.0.113.7' }), 'X-Forwarded-For')).toBeNull();
  });

  test('имя заголовка без учёта регистра', () => {
    expect(clientIp(h({ 'cf-connecting-ip': '203.0.113.7' }), 'CF-CONNECTING-IP')).toBe(
      '203.0.113.7',
    );
  });

  test('по умолчанию имя — из WEB_CLIENT_IP_HEADER', () => {
    const prev = process.env.WEB_CLIENT_IP_HEADER;
    process.env.WEB_CLIENT_IP_HEADER = 'X-Test-Client-IP';
    try {
      expect(clientIp(h({ 'X-Test-Client-IP': '203.0.113.7' }))).toBe('203.0.113.7');
    } finally {
      if (prev === undefined) delete process.env.WEB_CLIENT_IP_HEADER;
      else process.env.WEB_CLIENT_IP_HEADER = prev;
    }
  });
});
