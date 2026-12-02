import { useNavigate } from '@tanstack/react-router';
import { useEffect, useRef } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import { ApiError, isApiError } from '../../api/client';
import { paths } from '../../app/paths';
import { useSession } from '../../app/session';
import { Button, Form, FormError, TextField } from '../../ui';
import { cleanAccessReason } from '../captains/reason';
import { passProfileReason, useNicknameLookup } from './profileQueries';
import { ReasonField } from './ReasonGate';
import styles from './players.module.css';

type Values = { nickname: string; reason: string };

// Предел заголовка ника (контракт findPlayerByNickname): после декодирования — не длиннее 64 символов.
const NICKNAME_MAX = 64;

// Ошибка поиска по полю заголовка (422/400 validation.failed) → поле формы; Form раскладывает только body.*.
const HEADER_FIELDS: ReadonlyMap<string, keyof Values> = new Map<string, keyof Values>([
  ['header.X-WF-Lookup-Nickname', 'nickname'],
  ['header.X-WF-Access-Reason', 'reason'],
]);
const headerField = (field: string) => HEADER_FIELDS.get(field);

// Поиск игрока по нику (спека players §7.3; план players Task 8): ник и причина — только в памяти формы (без
// черновиков и адреса); найден — переход на профиль, причина передаётся ему в памяти вкладки (passProfileReason) и
// второй раз не спрашивается. Ошибка поиска — под формой (404 — «Игрок не найден»: в том числе вне ваших городов и
// без города), поля заголовков — у полей.
export function NicknameLookupForm() {
  const t = useTranslations('players.nickname');
  const lookup = useNicknameLookup();
  const navigate = useNavigate();
  const session = useSession();
  const staffId = (session.status === 'active' ? session.me.id : undefined) ?? '';
  const form = useForm<Values>({ defaultValues: { nickname: '', reason: '' } });
  const { query, busy, asked, n } = lookup;
  const error = asked && query.isError && !busy ? query.error : null;
  const found = asked && !busy ? query.data : undefined;

  // найден — на профиль один раз на отправку (StrictMode повторяет эффект)
  const went = useRef(0);
  useEffect(() => {
    if (!found || went.current === n) return;
    went.current = n;
    passProfileReason(found.user_id, staffId, lookup.reason());
    void navigate({ to: paths.player, params: { userId: found.user_id } });
  }, [found, n, staffId, lookup, navigate]);

  // поля заголовков из ответа сервера — к полям формы (фокус — на первое)
  useEffect(() => {
    if (!isApiError(error) || error.code !== 'validation.failed') return;
    let focused = false;
    for (const f of error.fields ?? []) {
      const name = headerField(f.field);
      if (!name) continue;
      form.setError(name, { type: f.code }, { shouldFocus: !focused });
      focused = true;
    }
  }, [error, form]);
  const fieldsOnly =
    isApiError(error) &&
    error.code === 'validation.failed' &&
    (error.fields ?? []).length > 0 &&
    (error.fields ?? []).every((f) => headerField(f.field) !== undefined);

  return (
    <Form
      form={form}
      showError={false}
      className={styles.form}
      onSubmit={(v) => lookup.search(v.nickname.trim(), cleanAccessReason(v.reason))}
    >
      <TextField
        name="nickname"
        label={t('nickname')}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        readOnly={busy}
        rules={{
          validate: {
            required: (v: string) => v.trim() !== '',
            maxLength: (v: string) => [...v.trim()].length <= NICKNAME_MAX,
          },
        }}
      />
      <ReasonField label={t('reason')} readOnly={busy} />
      {error && !fieldsOnly && (
        <FormError
          error={isApiError(error) ? error : new ApiError({ status: 0, code: 'internal' })}
        />
      )}
      <div className={styles.actions}>
        <Button type="submit" loading={busy || found !== undefined}>
          {t('submit')}
        </Button>
      </div>
    </Form>
  );
}
