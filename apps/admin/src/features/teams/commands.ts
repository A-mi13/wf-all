import type { Command } from '../../app/commands';
import { paths } from '../../app/paths';

// Команды палитры «Команд» (план teams 1, Task 11): только пути и ключи локалей — экран не импортировать (страж
// src/app/commands.test.ts). Право — как у пункта меню.
export const teamsCommands: Command[] = [
  {
    id: 'section.teams',
    group: 'section',
    labelKey: 'nav.teams',
    keywordsKey: 'palette.keywords.teams',
    icon: 'kit',
    permission: 'teams.teams.read',
    shortcut: 'g t',
    path: paths.teams,
    run: (ctx) => ctx.navigate({ to: paths.teams }),
  },
];
