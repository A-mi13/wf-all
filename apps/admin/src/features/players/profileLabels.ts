import { useCallback } from 'react';
import { useTranslations } from 'use-intl';

// Подписи значений профиля (спека players §3.2; контракт admin players): перечисления контракта открытые
// (x-extensible-enum) — незнакомое значение показывается общим текстом «Другое значение», а не ключом локали.
const POSITIONS = ['GK', 'DEF', 'MID', 'FWD', 'ANY'] as const;
const SKILLS = [
  'novice',
  'novice_plus',
  'amateur',
  'amateur_plus',
  'experienced',
  'experienced_plus',
  'semi_pro',
] as const;
const FEET = ['left', 'right', 'both'] as const;
const TIMES = [
  'weekday_morning',
  'weekday_day',
  'weekday_evening',
  'weekend_morning',
  'weekend_day',
  'weekend_evening',
] as const;
// поля профиля: и набор «для всех» (PublicField), и очищаемые (PlayerClearableField)
const FIELDS = [
  'display_name',
  'preferred_foot',
  'height_cm',
  'shirt_number',
  'favourite_club',
  'motto',
  'preferred_times',
  'age',
] as const;
const ACTIONS = ['granted', 'fields_changed', 'revoked'] as const;
const CLIENTS = ['mobile', 'web'] as const;

export const CLEARABLE = ['display_name', 'favourite_club', 'motto'] as const;
export type Clearable = (typeof CLEARABLE)[number];
export const CLEAR_REASONS = [
  'profanity',
  'spam',
  'personal_data',
  'impersonation',
  'other',
] as const;
export type ClearReason = (typeof CLEAR_REASONS)[number];

const known = <T extends string>(list: readonly T[], v: string): v is T =>
  (list as readonly string[]).includes(v);

const STATUS_TONE = {
  active: 'success',
  suspended: 'warning',
  banned: 'danger',
  pending_deletion: 'neutral',
} as const;
const isKnownStatus = (s: string): s is keyof typeof STATUS_TONE => Object.hasOwn(STATUS_TONE, s);

// Статус аккаунта чипом (список открытый — незнакомый общим текстом): карточка поиска по почте и профиль.
export function useStatusView() {
  const t = useTranslations('players');
  return (s: string) =>
    isKnownStatus(s)
      ? { tone: STATUS_TONE[s], text: t(`status.${s}`) }
      : { tone: 'neutral' as const, text: t('status.unknown') };
}

export function useProfileLabels() {
  const t = useTranslations('players');
  return {
    position: useCallback(
      (v: string) => (known(POSITIONS, v) ? t(`positions.${v}`) : t('unknown_value')),
      [t],
    ),
    skill: useCallback(
      (v: string) => (known(SKILLS, v) ? t(`skills.${v}`) : t('unknown_value')),
      [t],
    ),
    foot: useCallback((v: string) => (known(FEET, v) ? t(`feet.${v}`) : t('unknown_value')), [t]),
    time: useCallback((v: string) => (known(TIMES, v) ? t(`times.${v}`) : t('unknown_value')), [t]),
    field: useCallback(
      (v: string) => (known(FIELDS, v) ? t(`fields.${v}`) : t('unknown_value')),
      [t],
    ),
    action: useCallback(
      (v: string) => (known(ACTIONS, v) ? t(`consent_actions.${v}`) : t('unknown_value')),
      [t],
    ),
    client: useCallback(
      (v: string) => (known(CLIENTS, v) ? t(`clients.${v}`) : t('unknown_value')),
      [t],
    ),
    clearReason: useCallback((v: ClearReason) => t(`clear_reasons.${v}`), [t]),
  };
}
