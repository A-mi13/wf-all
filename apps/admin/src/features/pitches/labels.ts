import { useCallback } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import type { ChipTone } from '../../ui';

type Status = components['schemas']['PitchStatus'];
type Flag = components['schemas']['PitchQueueFlag'];
type Surface = components['schemas']['PitchSurface'];
type Kind = components['schemas']['PitchKind'];
type Reason = components['schemas']['PitchPhotoReportReason'];
type Format = components['schemas']['MatchFormat'];

// Подписи «Площадок»: статус поля, флаги очереди, покрытие, тип, причины жалоб на фото, форматы. Перечисления открытые
// (сервер новее сборки): незнакомое значение — «Другое значение», не пусто и не сам код.

const STATUS_TONE: Record<Status, ChipTone> = {
  pending: 'warning',
  published: 'success',
  rejected: 'danger',
  closed: 'neutral',
  merged: 'neutral',
};
const SURFACES: readonly Surface[] = [
  'artificial',
  'natural',
  'ground',
  'parquet',
  'asphalt',
  'sand',
  'rubber',
  'sport_floor',
];
const KINDS: readonly Kind[] = ['outdoor', 'indoor', 'covered'];
export const REPORT_REASONS: readonly Reason[] = ['people', 'offensive', 'not_this_pitch', 'other'];
const FLAG_LIST: readonly Flag[] = ['duplicate_nearby', 'no_photo', 'far_from_center'];

const isIn =
  <T extends string>(list: readonly T[]) =>
  (v: string): v is T =>
    (list as readonly string[]).includes(v);
const isStatus = (s: string): s is Status => s in STATUS_TONE;

export function useStatusView(): (status: string) => { tone: ChipTone; text: string } {
  const t = useTranslations('pitches.status');
  return useCallback(
    (status) => {
      if (!isStatus(status)) return { tone: 'neutral', text: t('unknown') };
      const text: Record<Status, string> = {
        pending: t('pending'),
        published: t('published'),
        rejected: t('rejected'),
        closed: t('closed'),
        merged: t('merged'),
      };
      return { tone: STATUS_TONE[status], text: text[status] };
    },
    [t],
  );
}

export function usePitchLabels() {
  const t = useTranslations('pitches');
  return {
    flag: (f: string) => (isIn(FLAG_LIST)(f) ? t(`flags.${f}`) : t('unknown')),
    surface: (s: string) => (isIn(SURFACES)(s) ? t(`surface.${s}`) : t('unknown')),
    kind: (k: string) => (isIn(KINDS)(k) ? t(`kind.${k}`) : t('unknown')),
    reason: (r: string) => (isIn(REPORT_REASONS)(r) ? t(`reasons.${r}`) : t('unknown')),
    // «5x5» контракта — «5×5» на экране
    format: (f: Format | string) => f.replace('x', '×'),
    author: (a: { nickname: string | null; deleted: boolean }) =>
      a.deleted || a.nickname === null ? t('deleted_author') : a.nickname,
  };
}
