import { useEffect, useId, useState } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button, CheckboxField, Form, Modal, SelectField, TextField, useToast } from '../../ui';
import { useClearPlayerFields } from './profileMutations';
import { CLEAR_REASONS, CLEARABLE, type Clearable, useProfileLabels } from './profileLabels';

type Profile = components['schemas']['AdminPlayerProfile'];
type Values = Record<Clearable, boolean> & { reason_code: string; comment: string };

// Предел комментария (контракт ClearPlayerFieldsRequest.comment).
const COMMENT_MAX = 1000;

// «Очистить поле…» (спека players §7.2–7.3): поля галочками (хотя бы одно; уже пустое — не ошибка, сервер это
// принимает), код причины из списка, комментарий — обязателен при «Другое» (пустой или из пробелов — ошибка поля до
// запроса; сервер ответил бы 422 body.comment). Сразу, без второго сотрудника; ответ 200 — профиль по ответу
// (мутация кладёт его в кэш), тост, окно закрыто. Ошибки (409 players.self_action, 404, сеть) — текст в окне,
// введённое цело. Введённое — dirty окна (закрытие спрашивает).
export function ClearFieldsDialog({
  profile,
  open,
  onClose,
}: {
  profile: Profile;
  open: boolean;
  onClose: () => void;
}) {
  const t = useTranslations('players.clear');
  const toast = useToast();
  const clear = useClearPlayerFields(profile.user_id);
  const formId = useId();
  const [dirty, setDirty] = useState(false);
  const submit = async (v: Values) => {
    const code = CLEAR_REASONS.find((c) => c === v.reason_code);
    // код обязателен правилом поля — без него форма сюда не дойдёт
    if (!code) return;
    const comment = v.comment.trim();
    await clear.mutateAsync({
      fields: CLEARABLE.filter((f) => v[f]),
      reason_code: code,
      ...(comment ? { comment } : {}),
    });
    toast.success(t('done'));
    onClose();
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('title', { name: profile.nickname })}
      description={t('text')}
      tone="danger"
      dismissible={!clear.isPending}
      dirty={dirty && !clear.isPending}
      footer={
        <Button type="submit" form={formId} variant="danger" loading={clear.isPending}>
          {t('submit')}
        </Button>
      }
    >
      <ClearForm formId={formId} profile={profile} onSubmit={submit} onDirty={setDirty} />
    </Modal>
  );
}

function ClearForm({
  formId,
  profile,
  onSubmit,
  onDirty,
}: {
  formId: string;
  profile: Profile;
  onSubmit: (v: Values) => Promise<void>;
  onDirty: (dirty: boolean) => void;
}) {
  const t = useTranslations('players.clear');
  const labels = useProfileLabels();
  const form = useForm<Values>({
    defaultValues: {
      display_name: false,
      favourite_club: false,
      motto: false,
      reason_code: '',
      comment: '',
    },
  });
  const { isDirty } = form.formState;
  useEffect(() => {
    onDirty(isDirty);
    return () => onDirty(false);
  }, [isDirty, onDirty]);
  return (
    <Form id={formId} form={form} onSubmit={onSubmit}>
      {CLEARABLE.map((f, i) => (
        <CheckboxField
          key={f}
          name={f}
          label={labels.field(f)}
          hint={profile[f] ? t('current', { value: profile[f] }) : t('current_empty')}
          // хотя бы одно поле — ошибка у первой галочки (фокус туда же); остальные перепроверяют её при изменении
          // (deps), иначе отметка «Девиз» после ошибки её не снимает (ревью C n1)
          rules={
            i === 0
              ? {
                  validate: () => CLEARABLE.some((x) => form.getValues(x)) || t('fields_required'),
                }
              : { deps: [CLEARABLE[0]] }
          }
        />
      ))}
      <SelectField
        name="reason_code"
        label={t('reason')}
        options={CLEAR_REASONS.map((c) => ({ value: c, label: labels.clearReason(c) }))}
        rules={{ required: true }}
      />
      <TextField
        name="comment"
        label={t('comment')}
        hint={t('comment_hint')}
        autoComplete="off"
        maxLength={COMMENT_MAX}
        rules={{
          maxLength: COMMENT_MAX,
          validate: {
            required: (v: string) => form.getValues('reason_code') !== 'other' || v.trim() !== '',
          },
        }}
      />
    </Form>
  );
}
