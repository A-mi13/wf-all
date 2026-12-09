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

type RejectCode = components['schemas']['PitchRejectionCode'];
type CloseCode = components['schemas']['PitchCloseCode'];
type TakeDownCode = components['schemas']['PitchPhotoTakeDownCode'];
type EditRejectCode = components['schemas']['PitchEditRejectionCode'];
type MergeReason = components['schemas']['PitchMergeReason'];
type EditStatus = components['schemas']['PitchEditStatus'];
type Field = components['schemas']['PitchField'];

// Коды решений (спека pitches §7.2, открытые enum): порядок — как в списке выбора.
export const REJECT_CODES: readonly RejectCode[] = [
  'duplicate',
  'wrong_location',
  'not_a_pitch',
  'inappropriate',
  'other',
];
export const CLOSE_CODES: readonly CloseCode[] = ['no_longer_exists', 'not_accessible', 'other'];
export const TAKE_DOWN_CODES: readonly TakeDownCode[] = [
  'not_this_pitch',
  'people',
  'inappropriate',
  'other',
];
export const EDIT_REJECT_CODES: readonly EditRejectCode[] = [
  'incorrect',
  'no_change',
  'inappropriate',
  'other',
];
export const MERGE_REASONS: readonly MergeReason[] = ['duplicate', 'other'];
const EDIT_STATUSES: readonly EditStatus[] = [
  'pending',
  'accepted',
  'rejected',
  'withdrawn',
  'closed',
];
const EDIT_STATUS_TONE: Record<EditStatus, ChipTone> = {
  pending: 'warning',
  accepted: 'success',
  rejected: 'danger',
  withdrawn: 'neutral',
  closed: 'neutral',
};
export const FIELDS: readonly Field[] = [
  'name',
  'address',
  'location',
  'district_id',
  'surface',
  'kind',
  'formats',
  'has_lighting',
  'has_changing_rooms',
  'has_parking',
  'bookable',
  'free',
  'price_per_hour_minor',
  'note',
];

// Подписи решений: причины отказа, закрытия, снятия фото, отказа по предложению, слияния; статус предложения; имя поля
// предложения. Незнакомое значение — «Другое значение».
export function useDecisionLabels() {
  const t = useTranslations('pitches');
  return {
    reject: (c: string) => (isIn(REJECT_CODES)(c) ? t(`reject_codes.${c}`) : t('unknown')),
    close: (c: string) => (isIn(CLOSE_CODES)(c) ? t(`close_codes.${c}`) : t('unknown')),
    takeDown: (c: string) => (isIn(TAKE_DOWN_CODES)(c) ? t(`take_down_codes.${c}`) : t('unknown')),
    editReject: (c: string) =>
      isIn(EDIT_REJECT_CODES)(c) ? t(`edit_reject_codes.${c}`) : t('unknown'),
    merge: (c: string) => (isIn(MERGE_REASONS)(c) ? t(`merge_reasons.${c}`) : t('unknown')),
    field: (f: string) => (isIn(FIELDS)(f) ? t(`fields.${f}`) : t('unknown')),
    editStatus: (s: string): { tone: ChipTone; text: string } =>
      isIn(EDIT_STATUSES)(s)
        ? { tone: EDIT_STATUS_TONE[s], text: t(`proposal_status.${s}`) }
        : { tone: 'neutral', text: t('unknown') },
  };
}
