import { useCallback } from 'react';
import { useTranslations } from 'use-intl';
import { type ApiError, unwrap } from '../../api/client';
import { useErrorText, useToast } from '../../ui';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { useAdminMutation } from '../../api/mutation';
import { useInvalidateApprovals } from '../approvals/queries';
import { useInvalidatePitches } from './queries';

type RejectCode = components['schemas']['PitchRejectionCode'];
type CloseCode = components['schemas']['PitchCloseCode'];
type TakeDownCode = components['schemas']['PitchPhotoTakeDownCode'];
type EditRejectCode = components['schemas']['PitchEditRejectionCode'];
type MergeReason = components['schemas']['PitchMergeReason'];
export type PitchPatch = components['schemas']['PitchAdminUpdate'];

// Решения модератора по площадке (спека pitches §7.2; план pitches Task 12). Ключ идемпотентности — один на действие
// (useAdminMutation: повтор с теми же значениями после неизвестного исхода — тот же ключ). После ответа — и успеха, и
// отказа — перечитывается всё «Площадок» (счётчик, очередь, карточка, жалобы, предложения): 409 version_conflict
// показывает свежие данные, решённое другим сотрудником — итог. Все решения — под одним ключом мутаций: пока одно
// идёт, кнопки других недоступны. Комментарий — без пробелов по краям, пустой не уходит; комментарии живут в кэше
// мутаций не дольше экрана (gcTime: 0).
export const DECIDE_KEY = ['pitches', 'decide'] as const;

// Предел комментария решения — PitchRejectRequest.comment и соседи (maxLength 1000).
export const COMMENT_MAX = 1000;

const comment = (v: string | undefined) => {
  const c = v?.trim();
  return c ? { comment: c } : {};
};

const header = (key: string) => ({ 'Idempotency-Key': key });

function useDecision<V, R>(run: (v: V, key: string) => Promise<R>) {
  const invalidate = useInvalidatePitches();
  return useAdminMutation(run, {
    mutationKey: DECIDE_KEY,
    gcTime: 0,
    onSettled: () => invalidate(),
  });
}

// «Принять и опубликовать»: photo_ids — ровно фото, отрисованные в карточке (§3.5.1).
export function usePublishPitch(id: string) {
  const api = useApi();
  return useDecision((v: { version: number; photo_ids: string[] }, key: string) =>
    unwrap(
      api.POST('/v1/pitches/{pitchId}/publish', {
        params: { path: { pitchId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

export function useRejectPitch(id: string) {
  const api = useApi();
  return useDecision(
    (v: { version: number; reason_code: RejectCode; comment: string }, key: string) =>
      unwrap(
        api.POST('/v1/pitches/{pitchId}/reject', {
          params: { path: { pitchId: id }, header: header(key) },
          body: { version: v.version, reason_code: v.reason_code, ...comment(v.comment) },
        }),
      ),
  );
}

export function useClosePitch(id: string) {
  const api = useApi();
  return useDecision(
    (v: { version: number; reason_code: CloseCode; comment: string }, key: string) =>
      unwrap(
        api.POST('/v1/pitches/{pitchId}/close', {
          params: { path: { pitchId: id }, header: header(key) },
          body: { version: v.version, reason_code: v.reason_code, ...comment(v.comment) },
        }),
      ),
  );
}

// Правка модератором: версия и только изменённые поля (собирает EditDialog).
export function useUpdatePitch(id: string) {
  const api = useApi();
  return useDecision((v: PitchPatch, key: string) =>
    unwrap(
      api.PATCH('/v1/pitches/{pitchId}', {
        params: { path: { pitchId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

export function useTakeDownPhoto(pitchId: string) {
  const api = useApi();
  return useDecision((v: { photoId: string; reason_code: TakeDownCode }, key: string) =>
    unwrap(
      api.POST('/v1/pitches/{pitchId}/photos/{photoId}/take-down', {
        params: { path: { pitchId, photoId: v.photoId }, header: header(key) },
        body: { reason_code: v.reason_code },
      }),
    ),
  );
}

// «Оставить все»: photo_ids — показанные непросмотренные фото (§3.5.1).
export function useReviewPhotos(pitchId: string) {
  const api = useApi();
  return useDecision((v: { photo_ids: string[] }, key: string) =>
    unwrap(
      api.POST('/v1/pitches/{pitchId}/photos/review', {
        params: { path: { pitchId }, header: header(key) },
        body: v,
      }),
    ),
  );
}

// «Оставить» по жалобам: reported_until — created_at самой новой показанной жалобы как пришёл (§3.5.2).
export function useDismissReports(pitchId: string) {
  const api = useApi();
  return useDecision((v: { photoId: string; reported_until: string }, key: string) =>
    unwrap(
      api.POST('/v1/pitches/{pitchId}/photos/{photoId}/reports/dismiss', {
        params: { path: { pitchId, photoId: v.photoId }, header: header(key) },
        body: { reported_until: v.reported_until },
      }),
    ),
  );
}

export function useAcceptProposal(id: string) {
  const api = useApi();
  return useDecision((v: { pitch_version: number }, key: string) =>
    unwrap(
      api.POST('/v1/pitch-edit-proposals/{proposalId}/accept', {
        params: { path: { proposalId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

export function useRejectProposal(id: string) {
  const api = useApi();
  return useDecision((v: { reason_code: EditRejectCode; comment: string }, key: string) =>
    unwrap(
      api.POST('/v1/pitch-edit-proposals/{proposalId}/reject', {
        params: { path: { proposalId: id }, header: header(key) },
        body: { reason_code: v.reason_code, ...comment(v.comment) },
      }),
    ),
  );
}

export type MergeVars = {
  into_pitch_id: string;
  source_version: number;
  target_version: number;
  confirm: string;
  reason_code: MergeReason;
  comment: string;
};

// Слияние — право «вдвоём» (§3.10 п. 4): 202 Approval; «Подтверждения» перечитываются (счётчик, «Мои»).
export function useMergePitch(id: string) {
  const api = useApi();
  const invalidate = useInvalidatePitches();
  const invalidateApprovals = useInvalidateApprovals();
  return useAdminMutation(
    (v: MergeVars, key: string) =>
      unwrap(
        api.POST('/v1/pitches/{pitchId}/merge', {
          params: { path: { pitchId: id }, header: header(key) },
          body: {
            into_pitch_id: v.into_pitch_id,
            source_version: v.source_version,
            target_version: v.target_version,
            confirm: v.confirm,
            reason_code: v.reason_code,
            ...comment(v.comment),
          },
        }),
      ),
    {
      mutationKey: DECIDE_KEY,
      gcTime: 0,
      onSuccess: () => invalidateApprovals(),
      onSettled: () => invalidate(),
    },
  );
}

// Решение опоздало (спека pitches §7.2, R10): данные устарели, поле или предложение уже в другом состоянии, его нет —
// окно закрывается, тост по коду; карточку перечитывает onSettled мутации (и после 500 или обрыва). Повтор тем же
// ключом после неизвестного исхода — 409 idempotency.replay_unavailable (решение записано, ответ потерян, ревью Task 9
// m3) — так же: «Данные устарели, обновите». Прочие отказы (self_action, правила полей, сеть) — false: текст в окне,
// введённое цело.
const STALE = new Set([
  'pitches.version_conflict',
  'pitches.invalid_transition',
  'pitches.not_found',
  'pitches.photo_not_found',
  'pitches.proposal_closed',
  'pitches.proposal_not_found',
]);

const REPLAYED = 'idempotency.replay_unavailable';

export function useStaleDecision(): (e: ApiError, close?: () => void) => boolean {
  const t = useTranslations('pitches.toasts');
  const toast = useToast();
  const errorText = useErrorText();
  return useCallback(
    (e, close) => {
      if (e.code === REPLAYED) toast.error(t('outdated'));
      else if (STALE.has(e.code)) toast.error(errorText(e));
      else return false;
      close?.();
      return true;
    },
    [t, toast, errorText],
  );
}
