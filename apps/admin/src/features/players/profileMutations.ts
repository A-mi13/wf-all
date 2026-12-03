import { useQueryClient } from '@tanstack/react-query';
import { unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { useAdminMutation } from '../../api/mutation';
import { profileKey } from './profileQueries';

type ClearRequest = components['schemas']['ClearPlayerFieldsRequest'];

// Очистка свободного текста профиля (clearPlayerProfileFields; спека players §7.2): сразу, без второго сотрудника;
// ключ идемпотентности — один на действие (useAdminMutation). Ответ — профиль после очистки: он кладётся в кэш
// профиля (setQueryData), повторного чтения нет — оно потребовало бы снова причину и дало бы лишнюю запись в журнале.
// Комментарий — свободный текст сотрудника, в кэше мутаций не живёт дольше экрана (gcTime 0).
export function useClearPlayerFields(userId: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useAdminMutation(
    (body: ClearRequest, key: string) =>
      unwrap(
        api.POST('/v1/players/profiles/{userId}/clear-fields', {
          params: { path: { userId }, header: { 'Idempotency-Key': key } },
          body,
        }),
      ),
    {
      gcTime: 0,
      onSuccess: (profile) => queryClient.setQueryData(profileKey(userId), profile),
    },
  );
}
