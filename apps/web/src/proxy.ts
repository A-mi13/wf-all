// Карточки игроков не индексируются (спека players §8.1, П4): X-Robots-Tag на всех ответах /p/* — 200, 404, 307 и
// превью. Cache-Control здесь не ставится: proxy не знает статус ответа, а его заголовок перезаписал бы no-store
// у 404 и 307 (шаг 1 плана).
import { NextResponse } from 'next/server';

export function proxy() {
  const res = NextResponse.next();
  res.headers.set('X-Robots-Tag', 'noindex, nofollow');
  return res;
}

export const config = { matcher: '/p/:path*' };
