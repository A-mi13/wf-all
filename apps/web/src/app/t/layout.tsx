// Общее для страниц /t/* (приглашение в команду, спека teams §7.4): шрифты дизайна и сброс отступа body — как у
// /p/* (src/app/p/layout.tsx): их получают и превью, и его 404.
import '@fontsource/oswald/600.css';
import '@fontsource/manrope/500.css';
import '@fontsource/manrope/700.css';
import './t.css';
import type { ReactNode } from 'react';

export default function TeamLayout({ children }: { children: ReactNode }) {
  return children;
}
