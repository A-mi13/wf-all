// «Открыть на карте» (спека pitches §7.3, Р27, Р32): Яндекс.Карты по координатам — запуск в РФ; сменить сервис —
// одна строка шаблона. pt — метка «долгота,широта» (документация Яндекса «Параметры URL»), z — масштаб двора, l=map —
// схема. Модератор сверяет адрес и точку глазами: геокодера нет (Р1).
export const MAP_LINK_TEMPLATE = 'https://yandex.ru/maps/?pt={lon},{lat}&z=17&l=map';

// 6 знаков (~0,1 м) без хвостовых нулей: String(1e-7) дал бы «1e-7», которого карта не разберёт.
const coord = (n: number) => n.toFixed(6).replace(/\.?0+$/, '');

export function mapLink(lat: number, lon: number): string {
  return MAP_LINK_TEMPLATE.replace('{lon}', coord(lon)).replace('{lat}', coord(lat));
}
