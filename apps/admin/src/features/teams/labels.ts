import { useCallback } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import type { ChipTone } from '../../ui';

type Status = components['schemas']['TeamStatus'];
type PauseReason = components['schemas']['TeamPauseReason'];
type ArchiveReason = components['schemas']['TeamArchiveReason'];
type Role = components['schemas']['TeamRole'];
type Reason = components['schemas']['TeamModerationReason'];
type Color = components['schemas']['TeamColor'];

// Подписи «Команд»: статус, причины паузы и архива, роль в составе, причина решения модератора, цвета формы, формат.
// Перечисления открытые (сервер новее сборки): незнакомое значение — «Другое значение», не пусто и не сам код.

const STATUS_TONE: Record<Status, ChipTone> = {
  active: 'success',
  paused: 'warning',
  archived: 'neutral',
};
const PAUSE_REASONS: readonly PauseReason[] = [
  'captain_banned',
  'captain_deleted',
  'captain_permit_revoked',
  'captain_away',
];
const ARCHIVE_REASONS: readonly ArchiveReason[] = ['disbanded', 'moderator', 'abandoned'];
const ROLES: readonly Role[] = ['captain', 'vice', 'member'];
// Причины решения модератора (R13) — порядок списка выбора.
export const MODERATION_REASONS: readonly Reason[] = [
  'offensive',
  'personal_data',
  'advertising',
  'impersonation',
  'inactive',
  'other',
];
const COLORS: readonly Color[] = [
  'white',
  'black',
  'red',
  'blue',
  'navy',
  'sky',
  'green',
  'yellow',
  'orange',
  'purple',
  'maroon',
  'grey',
];

const isIn =
  <T extends string>(list: readonly T[]) =>
  (v: string): v is T =>
    (list as readonly string[]).includes(v);
const isStatus = (s: string): s is Status => Object.hasOwn(STATUS_TONE, s);

export function useTeamLabels() {
  const t = useTranslations('teams');
  return {
    status: useCallback(
      (s: string): { tone: ChipTone; text: string } =>
        isStatus(s)
          ? { tone: STATUS_TONE[s], text: t(`status.${s}`) }
          : { tone: 'neutral', text: t('unknown') },
      [t],
    ),
    pause: useCallback(
      (r: string) => (isIn(PAUSE_REASONS)(r) ? t(`pause_reasons.${r}`) : t('unknown')),
      [t],
    ),
    archive: useCallback(
      (r: string) => (isIn(ARCHIVE_REASONS)(r) ? t(`archive_reasons.${r}`) : t('unknown')),
      [t],
    ),
    role: useCallback((r: string) => (isIn(ROLES)(r) ? t(`roles.${r}`) : t('unknown')), [t]),
    reason: useCallback(
      (r: string) => (isIn(MODERATION_REASONS)(r) ? t(`reasons.${r}`) : t('unknown')),
      [t],
    ),
    color: useCallback((c: string) => (isIn(COLORS)(c) ? t(`colors.${c}`) : t('unknown')), [t]),
    // «5x5» контракта — «5×5» на экране
    format: (f: string) => f.replace('x', '×'),
    // у удалённой учётки сервер отдаёт псевдоним — показываем пометку, а не его
    player: (p: { nickname: string; deleted: boolean }) =>
      p.deleted ? t('deleted_player') : p.nickname,
  };
}
