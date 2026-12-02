import type { NextConfig } from 'next';
import createNextIntlPlugin from 'next-intl/plugin';

// /v1/* проксируется в публичный API: браузер ходит на свой origin, CORS не нужен.
const apiOrigin = process.env.WF_API_ORIGIN ?? 'http://127.0.0.1:8080';

const config: NextConfig = {
  // Каталог сборки: e2e prod-card собирает в .next/e2e-card со своим WF_API_ORIGIN (мок) — rewrites
  // фиксируются при сборке, и общая .next не должна остаться с адресом мока.
  distDir: process.env.WF_NEXT_DIST_DIR || '.next',
  // Сборка e2e prod-card пропускает проверку типов (минуты на загруженной машине): типы проверяет
  // `pnpm typecheck` в web:ci; обычная сборка (`next build`) проверяет их как раньше.
  typescript: { ignoreBuildErrors: process.env.WF_NEXT_SKIP_TYPECHECK === '1' },
  transpilePackages: ['@wf/i18n', '@wf/icons', '@wf/tokens'],
  // превью карточки читает шрифты с диска (process.cwd()) — в трассировку для standalone-сборки
  outputFileTracingIncludes: {
    '/p/[nickname]/opengraph-image': ['./src/app/p/[nickname]/fonts/*.woff'],
  },
  async rewrites() {
    return [{ source: '/v1/:path*', destination: `${apiOrigin}/v1/:path*` }];
  },
};

export default createNextIntlPlugin()(config);
