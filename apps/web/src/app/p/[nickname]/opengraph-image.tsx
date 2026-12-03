// Превью карточки для мессенджеров (спека players §8.2): 1200×630, только ядро — стандартный аватар, ник, позиция,
// уровень, город. Динамически, запрос к API — no-store (как у страницы); 200 — public, max-age=60 без SWR (граница
// отзыва — 60 с), скрыт или нет — 404 с no-store. Заголовки ставятся явно: без них ImageResponse в проде отдаёт свой
// Cache-Control (шаг 1 плана).
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { ICONS, type IconLayer } from '@wf/icons';
import { tokens } from '@wf/tokens';
import { getTranslations } from 'next-intl/server';
import { ImageResponse } from 'next/og';
import { loadCard, unexpected } from './card';
import { covered, woffCodepoints } from './glyphs';
import { NICK_BOX, nickFontSize } from './meta';

export const dynamic = 'force-dynamic';
export const size = { width: 1200, height: 630 };
export const contentType = 'image/png';

// Файлы рядом с маршрутом; путь — от process.cwd(): `new URL(…, import.meta.url)` Turbopack подменяет своим URL,
// и fs его не читает (шаг 1). Для standalone-сборки файлы включены в трассировку (next.config.ts).
const DIR = join(process.cwd(), 'src/app/p/[nickname]');

// Satori читает .woff (не .woff2). Каждое подмножество — своё имя семейства: два файла под одним именем Satori не
// склеивает, и кириллица ушла бы во встроенный шрифт (шаг 1). Oswald и Manrope — SIL OFL 1.1 (NOTICE).
const SUBSETS = ['latin', 'latin-ext', 'cyrillic', 'cyrillic-ext'] as const;
const FACES = [
  { family: 'Oswald', file: 'oswald', weight: 600 },
  { family: 'Manrope', file: 'manrope', weight: 500 },
  { family: 'Manrope', file: 'manrope', weight: 700 },
] as const;
const familyList = (family: string) => SUBSETS.map((sub) => `'${family} ${sub}'`).join(', ');

type Font = { name: string; data: Buffer; weight: 500 | 600 | 700; style: 'normal' };
// глифы начертания — объединение cmap его подмножеств: текст рисуется, только если весь в них (glyphs.ts)
type Glyphs = Record<'oswald600' | 'manrope500' | 'manrope700', Set<number>>;
let assets: Promise<{ fonts: Font[]; glyphs: Glyphs }> | undefined;

function loadAssets() {
  assets ??= (async () => {
    const fonts = await Promise.all(
      FACES.flatMap(({ family, file, weight }) =>
        SUBSETS.map(async (sub) => ({
          name: `${family} ${sub}`,
          data: await readFile(join(DIR, 'fonts', `${file}-${sub}-${weight}-normal.woff`)),
          weight,
          style: 'normal' as const,
        })),
      ),
    );
    const glyphsOf = (file: string, weight: number) => {
      const set = new Set<number>();
      for (const f of fonts) {
        if (f.weight === weight && f.name.toLowerCase().startsWith(file)) {
          for (const c of woffCodepoints(f.data)) set.add(c);
        }
      }
      return set;
    };
    const glyphs: Glyphs = {
      oswald600: glyphsOf('oswald', 600),
      manrope500: glyphsOf('manrope', 500),
      manrope700: glyphsOf('manrope', 700),
    };
    return { fonts, glyphs };
  })();
  // сбой чтения не залипает: следующий запрос прочитает файлы заново
  assets.catch(() => (assets = undefined));
  return assets;
}

const dark = (name: keyof typeof tokens.color) => {
  const c = tokens.color[name];
  return typeof c === 'string' ? c : c.dark;
};

// Стандартный аватар — иконка avatar из @wf/icons (как на странице). Satori не знает CSS-классов, поэтому цвет
// слоя по роли — атрибутом, значением токена тёмной темы (превью всегда тёмное).
const ROLE_COLOR: Partial<Record<IconLayer['role'], string>> = {
  object: dark('text-muted'),
  detail: dark('text-subtle'),
  accent: dark('accent-ink'),
};
const AVATAR = (() => {
  const def = ICONS.avatar;
  const paths = def.layers.map((l) => {
    const color = ROLE_COLOR[l.role] ?? dark('text-muted');
    return l.paint === 'stroke'
      ? `<path d="${l.d}" fill="none" stroke="${color}" stroke-width="${l.width}" stroke-linecap="round" stroke-linejoin="round"/>`
      : `<path d="${l.d}" fill="${color}"/>`;
  });
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${def.viewBox}">${paths.join('')}</svg>`;
  return `data:image/svg+xml;base64,${Buffer.from(svg).toString('base64')}`;
})();

export default async function Image({ params }: { params: Promise<{ nickname: string }> }) {
  // сегмент картинки Next отдаёт уже раскодированным (шаг 1)
  const res = await loadCard((await params).nickname);
  if (!res.ok) {
    if (res.status === 404)
      return new Response(null, { status: 404, headers: { 'Cache-Control': 'no-store' } });
    throw unexpected(res.status);
  }
  const { card } = res;
  const [{ fonts, glyphs }, t, app] = await Promise.all([
    loadAssets(),
    getTranslations('player'),
    getTranslations('app'),
  ]);
  // Текст вне глифов загруженных шрифтов в картинку не попадает: иначе next/og запросит для него Google Fonts
  // (ник, город — ПД третьему лицу) или CDN эмодзи и при сбое сети напишет текст в лог (ревью Task 9, раунд 2).
  // Ник остаётся в og:title страницы — это мета-текст без сетевых запросов.
  const fit = (text: string | null | undefined, set: Set<number>) =>
    text && covered(text, set) ? text : null;
  const nickname = fit(card.nickname, glyphs.oswald600);
  const skill = fit(card.effective_skill && t(`skill.${card.effective_skill}`), glyphs.manrope700);
  const line = fit(
    [
      fit(t(`position.${card.primary_position}`), glyphs.manrope500),
      fit(card.city?.name, glyphs.manrope500),
    ]
      .filter(Boolean)
      .join(t('separator')),
    glyphs.manrope500,
  );
  const brand = fit(app('title'), glyphs.oswald600);

  return new ImageResponse(
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        width: '100%',
        height: '100%',
        padding: 64,
        background: dark('bg'),
        color: dark('text'),
        fontFamily: familyList('Manrope'),
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 56,
          padding: 56,
          borderRadius: 40,
          background: dark('pitch'),
          border: `2px solid ${dark('border-strong')}`,
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: 240,
            height: 240,
            borderRadius: 120,
            background: dark('bg-elevated'),
            border: `2px solid ${dark('border-strong')}`,
          }}
        >
          {/* eslint-disable-next-line @next/next/no-img-element -- Satori рисует только <img>, next/image здесь нет */}
          <img src={AVATAR} width={180} height={180} alt="" />
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', width: NICK_BOX }}>
          {nickname && (
            <div
              style={{
                fontFamily: familyList('Oswald'),
                fontWeight: 600,
                // кегль по длине: ник одной строкой целиком в колонке (ревью I1)
                fontSize: nickFontSize(nickname),
                lineHeight: 1.1,
                whiteSpace: 'nowrap',
              }}
            >
              {nickname}
            </div>
          )}
          {line && (
            <div
              style={{ marginTop: 12, fontWeight: 500, fontSize: 40, color: dark('text-muted') }}
            >
              {line}
            </div>
          )}
          {skill && (
            <div style={{ display: 'flex', marginTop: 24 }}>
              <div
                style={{
                  padding: '8px 20px',
                  borderRadius: 12,
                  background: dark('chip-accent-bg'),
                  color: dark('accent-ink'),
                  fontWeight: 700,
                  fontSize: 32,
                }}
              >
                {skill}
              </div>
            </div>
          )}
        </div>
      </div>
      <div
        style={{
          fontFamily: familyList('Oswald'),
          fontWeight: 600,
          fontSize: 40,
          color: dark('accent-ink'),
        }}
      >
        {brand}
      </div>
    </div>,
    { ...size, fonts, headers: { 'Cache-Control': 'public, max-age=60' } },
  );
}
