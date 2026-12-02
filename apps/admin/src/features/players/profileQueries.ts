import { useQuery } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import { ONE_SHOT } from '../../app/query';
import { encodeAccessReason } from '../captains/reason';

// Игровой профиль для сотрудника (спека players §7.1–7.3; план players Task 8): поиск по нику (findPlayerByNickname)
// и чтение профиля (getPlayerProfileAdmin). Имя и поля профиля — ПД (U6), поэтому оба чтения — только с причиной:
// заголовок X-WF-Access-Reason (и ник — X-WF-Lookup-Nickname) в percent-encoding; каждое чтение сервер пишет в
// журнал, поэтому запрос — только по явному действию: staleTime ∞, retry false, без перезапросов по фокусу окна и
// сети, кэш живёт, пока есть экран (gcTime 0), смена сотрудника его удаляет (ONE_SHOT). Ник и причина — только в
// памяти экрана (ref): ни ключа кэша, ни адреса, ни storage.
export const PROFILE_READ = 'players.profiles.read';
export const PROFILE_MODERATE = 'players.profiles.moderate';

const ONE_READ = {
  staleTime: Infinity,
  gcTime: 0,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  meta: ONE_SHOT,
} as const;

export const nicknameLookupKey = (n: number) => ['players', 'lookup', n] as const;

// Поиск по нику: номер отправки в ключе — ответ прошлой не показывается под новым ником; повторная отправка, пока
// идёт чтение, гасится.
export function useNicknameLookup() {
  const api = useApi();
  const request = useRef({ nickname: '', reason: '' });
  const [n, setN] = useState(0);
  const query = useQuery({
    queryKey: nicknameLookupKey(n),
    queryFn: () =>
      unwrap(
        api.GET('/v1/players/lookup', {
          params: {
            header: {
              'X-WF-Lookup-Nickname': encodeURIComponent(request.current.nickname),
              'X-WF-Access-Reason': encodeAccessReason(request.current.reason),
            },
          },
        }),
      ),
    enabled: n > 0,
    ...ONE_READ,
  });
  const busy = n > 0 && (query.isFetching || query.isPending);
  return {
    n,
    query,
    busy,
    asked: n > 0,
    // причина, с которой ушла последняя отправка (передаётся профилю — второй раз не спрашивается)
    reason: () => request.current.reason,
    // nickname и reason — уже очищенные; вызов, пока идёт прошлый поиск, — ничего
    search(nickname: string, reason: string) {
      if (busy) return;
      request.current = { nickname, reason };
      setN((x) => x + 1);
    },
  };
}

export type NicknameLookup = ReturnType<typeof useNicknameLookup>;

export const profileKey = (userId: string) => ['players', 'profile', userId] as const;

// Профиль: хук вызывается только с причиной — без неё страница его не монтирует (ReasonGate); причина — в
// замыкании queryFn, не в ключе.
export function usePlayerProfile(userId: string, reason: string) {
  const api = useApi();
  return useQuery({
    queryKey: profileKey(userId),
    queryFn: () =>
      unwrap(
        api.GET('/v1/players/profiles/{userId}', {
          params: {
            path: { userId },
            header: { 'X-WF-Access-Reason': encodeAccessReason(reason) },
          },
        }),
      ),
    ...ONE_READ,
  });
}

// Причина из формы поиска по нику — профилю, в памяти вкладки (спека §7.3: второй раз не спрашивается). Не в
// состоянии истории: history.state переживает F5 и «Назад/Вперёд» (браузер хранит его с записью), а причина живёт
// не дольше экрана (правило admin-identity, R19). Запись — на одного игрока и сотрудника; профиль забирает её при
// первом показе (peek в инициализаторе состояния, drop — эффектом: StrictMode-повтор её не теряет), повторный заход
// на ту же запись истории и F5 спрашивают причину снова.
type Handoff = { userId: string; staffId: string; reason: string };
let handoff: Handoff | null = null;

export function passProfileReason(userId: string, staffId: string, reason: string) {
  handoff = { userId, staffId, reason };
}

export function peekProfileReason(userId: string, staffId: string): string | null {
  return handoff && handoff.userId === userId && handoff.staffId === staffId
    ? handoff.reason
    : null;
}

export function dropProfileReason(userId: string) {
  if (handoff?.userId === userId) handoff = null;
}
