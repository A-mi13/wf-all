import { type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import { Button, EmptyState, Form, Modal, PageHeader, TextField } from '../../ui';
import { cleanAccessReason, reasonProblem } from '../captains/reason';
import styles from './players.module.css';

// Поле причины доступа к ПД игрока (R19, R41): 3–200 символов (кодовые точки), однострочное; безопасные невидимые
// срезаются (cleanAccessReason), прочие управляющие и форматные — ошибка поля; подсказка «не указывайте ПД игрока» —
// причина в журнале неизменяема. Та же проверка, что у поиска по почте и контактов заявителя (captains/reason.ts).
export function ReasonField({
  name = 'reason',
  label,
  autoFocus,
  readOnly,
}: {
  name?: string;
  label: string;
  autoFocus?: boolean;
  readOnly?: boolean;
}) {
  const t = useTranslations('players.lookup');
  return (
    <TextField
      name={name}
      label={label}
      hint={t('reason_hint')}
      autoComplete="off"
      spellCheck={false}
      autoFocus={autoFocus}
      readOnly={readOnly}
      rules={{
        validate: {
          format: (v: string) =>
            reasonProblem(cleanAccessReason(v)) !== 'format' || t('reason_invalid'),
          minLength: (v: string) => reasonProblem(cleanAccessReason(v)) !== 'minLength',
          maxLength: (v: string) => reasonProblem(cleanAccessReason(v)) !== 'maxLength',
        },
      }}
    />
  );
}

// Ворота причины профиля (спека players §7.3, ревью спеки m16): пока причины нет, страница показывает только
// диалог — запрос профиля не уходит (children — функция от причины, без неё не вызывается). Причина — только в памяти экрана: onReason отдаёт её
// странице (очищенной). Закрыли диалог без причины — не тупик: заглушка с «Указать причину» открывает его снова
// (возврат к списку — BackLink каркаса).
export function ReasonGate({
  title,
  reason,
  onReason,
  children,
}: {
  // заголовок страницы, пока причины нет (h1)
  title: string;
  reason: string | null;
  onReason: (reason: string) => void;
  // страница с причиной — рендерится только когда она есть
  children: (reason: string) => ReactNode;
}) {
  const t = useTranslations('players.profile');
  const [open, setOpen] = useState(true);
  const [dirty, setDirty] = useState(false);
  const formId = useId();
  // закрыли без причины — фокус на «Указать причину», не на body (WCAG 2.4.3, ревью T8 m2): Overlay вернул бы его
  // открывателю, а им был body или ссылка прошлой страницы; эффект родителя идёт после уборки окна
  const reopen = useRef<HTMLButtonElement>(null);
  const was = useRef(open);
  useEffect(() => {
    if (was.current && !open) reopen.current?.focus();
    was.current = open;
  }, [open]);
  if (reason !== null) return <>{children(reason)}</>;
  return (
    <div className={styles.page}>
      <PageHeader title={title} />
      <EmptyState
        illustration="private"
        title={t('reason_needed_title')}
        text={t('reason_needed_text')}
        action={
          <Button ref={reopen} variant="secondary" onClick={() => setOpen(true)}>
            {t('reason_open')}
          </Button>
        }
      />
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t('reason_title')}
        description={t('reason_text')}
        dirty={dirty}
        footer={
          <Button type="submit" form={formId}>
            {t('reason_submit')}
          </Button>
        }
      >
        <ReasonForm formId={formId} onReason={onReason} onDirty={setDirty} />
      </Modal>
    </div>
  );
}

function ReasonForm({
  formId,
  onReason,
  onDirty,
}: {
  formId: string;
  onReason: (reason: string) => void;
  onDirty: (dirty: boolean) => void;
}) {
  const t = useTranslations('players.profile');
  const form = useForm<{ reason: string }>({ defaultValues: { reason: '' } });
  const { isDirty } = form.formState;
  useEffect(() => {
    onDirty(isDirty);
    return () => onDirty(false);
  }, [isDirty, onDirty]);
  return (
    <Form id={formId} form={form} onSubmit={(v) => onReason(cleanAccessReason(v.reason))}>
      <ReasonField label={t('reason')} autoFocus />
    </Form>
  );
}
