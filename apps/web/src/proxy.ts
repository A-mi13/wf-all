// Карточки игроков и приглашения в команду не индексируются (спека players §8.1, П4; teams §7.4): X-Robots-Tag на всех
// ответах /p/* и /t/* — 200, 404, 307 и превью. Страница /t/*: код ссылки — во фрагменте `#invite=` (на сервер не
// приходит); Referrer-Policy: no-referrer — защита в глубину, адрес страницы не уходит в Referer (R11). Cache-Control
// здесь не ставится: proxy не знает статус ответа, а его заголовок перезаписал бы no-store у 404 и 307 (шаг 1 плана
// players).
import { type NextRequest, NextResponse } from 'next/server';

export function proxy(request: NextRequest) {
  const res = NextResponse.next();
  res.headers.set('X-Robots-Tag', 'noindex, nofollow');
  const path = request.nextUrl.pathname;
  if (path === '/t' || path.startsWith('/t/')) res.headers.set('Referrer-Policy', 'no-referrer');
  return res;
}

export const config = { matcher: ['/p/:path*', '/t/:path*'] };
