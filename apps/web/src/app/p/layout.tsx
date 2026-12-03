// Общее для страниц /p/*: шрифты дизайна (Oswald, Manrope из @fontsource — и карточке, и её 404) и сброс отступа
// body. Глобальный CSS веба отступ не сбрасывает, поэтому сброс — здесь, в рамках маршрута (ревью Task 9, m1, m2).
import '@fontsource/oswald/600.css';
import '@fontsource/manrope/500.css';
import '@fontsource/manrope/700.css';
import './p.css';
import type { ReactNode } from 'react';

export default function PlayerLayout({ children }: { children: ReactNode }) {
  return children;
}
