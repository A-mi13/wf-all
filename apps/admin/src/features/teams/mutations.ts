import { useCallback } from 'react';
import { useTranslations } from 'use-intl';
import type { ApiError } from '../../api/client';
import { unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { useAdminMutation } from '../../api/mutation';
import { useErrorText, useToast } from '../../ui';
import { useInvalidateTeams } from './queries';

type Reason = components['schemas']['TeamModerationReason'];
type ClaimRejectReason = components['schemas']['TeamCaptaincyClaimRejectReason'];

// Решения модератора о команде (спека teams §7.2; план teams 1, Task 11): очистка описания, принудительное
// переименование, архив. Ключ идемпотентности — один на действие (useAdminMutation: повтор с теми же значениями после
// неизвестного исхода — тот же ключ). version — карточки, показанной при открытии окна (её передаёт окно), а не
// перечитанной. После любого ответа — и успеха, и отказа — перечитывается всё «Команд»: 409 version_conflict
// показывает свежие данные. Все решения — под одним ключом мутаций: пока одно идёт, кнопки других недоступны.
export const DECIDE_KEY = ['teams', 'decide'] as const;

const header = (key: string) => ({ 'Idempotency-Key': key });

function useDecision<V, R>(run: (v: V, key: string) => Promise<R>) {
  const invalidate = useInvalidateTeams();
  return useAdminMutation(run, {
    mutationKey: DECIDE_KEY,
    gcTime: 0,
    onSettled: () => invalidate(),
  });
}

export function useClearTeamDescription(id: string) {
  const api = useApi();
  return useDecision((v: { reason_code: Reason; version: number }, key: string) =>
    unwrap(
      api.POST('/v1/teams/{teamId}/clear-description', {
        params: { path: { teamId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

export function useForceRenameTeam(id: string) {
  const api = useApi();
  return useDecision((v: { name: string; reason_code: Reason; version: number }, key: string) =>
    unwrap(
      api.POST('/v1/teams/{teamId}/force-rename', {
        params: { path: { teamId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

export function useArchiveTeam(id: string) {
  const api = useApi();
  return useDecision((v: { reason_code: Reason; version: number }, key: string) =>
    unwrap(
      api.POST('/v1/teams/{teamId}/archive', {
        params: { path: { teamId: id }, header: header(key) },
        body: v,
      }),
    ),
  );
}

// Решения по запросу «капитан пропал» (план teams 2, Task 10, R17): одобрить (заявителю создаётся передача) и
// отклонить с причиной. Тот же ключ мутаций и та же инвалидация: после ответа перечитаны блок запроса, список и
// карточка.
export function useApproveClaim(claimId: string) {
  const api = useApi();
  return useDecision((_: void, key: string) =>
    unwrap(
      api.POST('/v1/captaincy-claims/{claimId}/approve', {
        params: { path: { claimId }, header: header(key) },
      }),
    ),
  );
}

export function useRejectClaim(claimId: string) {
  const api = useApi();
  return useDecision((v: { reason_code: ClaimRejectReason }, key: string) =>
    unwrap(
      api.POST('/v1/captaincy-claims/{claimId}/reject', {
        params: { path: { claimId }, header: header(key) },
        body: v,
      }),
    ),
  );
}

// Решение опоздало: команду изменили (version_conflict), её больше нет в ваших городах (not_found) или запрос
// капитанства закрыт (request_closed) — окно
// закрывается, тост по коду; карточку перечитывает onSettled мутации. Повтор тем же ключом после неизвестного исхода —
// 409 idempotency.replay_unavailable (решение записано, ответ потерян) — так же: «Данные устарели, обновите». Прочие
// отказы (self_action, name_taken, transfer_exists, правила полей, сеть) — false: текст в окне, введённое цело.
const STALE = new Set(['teams.version_conflict', 'teams.not_found', 'teams.request_closed']);
const REPLAYED = 'idempotency.replay_unavailable';

export function useStaleDecision(): (e: ApiError, close: () => void) => boolean {
  const t = useTranslations('teams.toasts');
  const toast = useToast();
  const errorText = useErrorText();
  return useCallback(
    (e, close) => {
      if (e.code === REPLAYED) toast.error(t('outdated'));
      else if (STALE.has(e.code)) toast.error(errorText(e));
      else return false;
      close();
      return true;
    },
    [t, toast, errorText],
  );
}
