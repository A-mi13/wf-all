import type { Command } from '../../app/commands';
import { paths } from '../../app/paths';

// Команды палитры «Площадок» (план pitches Task 11): только пути и ключи локалей — экран не импортировать (страж
// src/app/commands.test.ts). Право — как у пункта меню.
export const pitchesCommands: Command[] = [
  {
    id: 'section.pitches',
    group: 'section',
    labelKey: 'nav.pitches',
    keywordsKey: 'palette.keywords.pitches',
    icon: 'pitch',
    permission: 'pitches.pitches.read',
    shortcut: 'g l',
    path: paths.pitches,
    run: (ctx) => ctx.navigate({ to: paths.pitches }),
  },
];
