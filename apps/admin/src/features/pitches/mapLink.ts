// «Открыть на карте» (спека pitches §7.3, Р27, Р32): OpenStreetMap по координатам (российские сервисы не используем —
// решение пользователя 08.12); сменить сервис — одна строка шаблона. mlat/mlon — метка на точке, #map=<масштаб>/<широта>/
// <долгота> — центр и масштаб двора 17 (вики OSM «Browsing», «Using URL parameters»). Модератор сверяет адрес и точку
// глазами: геокодера нет (Р1).
export const MAP_LINK_TEMPLATE =
  'https://www.openstreetmap.org/?mlat={lat}&mlon={lon}#map=17/{lat}/{lon}';

// 6 знаков (~0,1 м) без хвостовых нулей: String(1e-7) дал бы «1e-7», которого карта не разберёт.
const coord = (n: number) => n.toFixed(6).replace(/\.?0+$/, '');

export function mapLink(lat: number, lon: number): string {
  return MAP_LINK_TEMPLATE.replaceAll('{lat}', coord(lat)).replaceAll('{lon}', coord(lon));
}
