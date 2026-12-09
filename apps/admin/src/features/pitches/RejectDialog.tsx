import { type ReactNode, useId } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { ApiError } from '../../api/client';
import type { components } from '../../api/gen/admin';
import { Button, Form, Modal, type Option, SelectField, TextField, useToast } from '../../ui';
import { REJECT_CODES, useDecisionLabels } from './labels';
import { COMMENT_MAX, useRejectPitch, useStaleDecision } from './mutations';

type Pitch = components['schemas']['AdminPitch'];
export type ReasonValues = { code: string; comment: string };

// Окно решения с причиной (общее для отказа, закрытия, снятия фото и отказа по предложению; спека pitches §7.2–§7.3):
// код из списка и комментарий; при «Другое» комментарий обязателен — без него (пустой или из пробелов) кнопка
// неактивна, запроса нет. Закрытое окно не рендерится — при новом открытии форма чистая; пока идёт запрос, окно не
// закрывается (dismissible), введённое защищено вопросом «Уйти без сохранения?» (dirty).
export function ReasonDialog(props: {
  open: boolean;
  onClose: () => void;
  title: string;
  description: ReactNode;
  submitLabel: string;
  codes: Option[];
  initialCode?: string;
  // false — окна без комментария (снятие фото)
  comment: string | false;
  hint?: (code: string) => ReactNode;
  pending: boolean;
  onSubmit: (v: ReasonValues) => Promise<void>;
  onError: (e: ApiError) => boolean;
}) {
  if (!props.open) return null;
  return <ReasonModal {...props} />;
}

function ReasonModal({
  onClose,
  title,
  description,
  submitLabel,
  codes,
  initialCode,
  comment,
  hint,
  pending,
  onSubmit,
  onError,
}: Parameters<typeof ReasonDialog>[0]) {
  const t = useTranslations('pitches.reason');
  const formId = useId();
  const form = useForm<ReasonValues>({ defaultValues: { code: initialCode ?? '', comment: '' } });
  const code = useWatch({ control: form.control, name: 'code' });
  const text = useWatch({ control: form.control, name: 'comment' });
  const ready = code !== '' && (comment === false || code !== 'other' || text.trim() !== '');
  const { isDirty } = form.formState;
  return (
    <Modal
      open
      onClose={onClose}
      title={title}
      description={description}
      tone="danger"
      dismissible={!pending}
      dirty={isDirty && !pending}
      footer={
        <Button
          type="submit"
          form={formId}
          variant="danger"
          loading={pending}
          disabled={!ready && !pending}
        >
          {submitLabel}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={onSubmit} onError={onError}>
        <SelectField
          name="code"
          label={t('code')}
          placeholder={t('choose')}
          options={codes}
          rules={{ required: true }}
        />
        {hint?.(code)}
        {comment !== false && (
          <TextField
            name="comment"
            label={comment}
            hint={code === 'other' ? t('comment_required') : undefined}
            autoComplete="off"
            maxLength={COMMENT_MAX}
            rules={{ maxLength: COMMENT_MAX }}
          />
        )}
      </Form>
    </Modal>
  );
}

// «Отклонить» поле на проверке (§7.3): при флаге «дубль рядом» причина duplicate выбрана заранее. 200 — тост, окно
// закрыто, карточка перечитана; устаревшее — тост и закрытое окно; self_action и прочее — текст в окне.
export function RejectDialog({
  pitch,
  open,
  onClose,
}: {
  pitch: Pitch;
  open: boolean;
  onClose: () => void;
}) {
  const t = useTranslations('pitches');
  const labels = useDecisionLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const reject = useRejectPitch(pitch.id);
  const submit = async (v: ReasonValues) => {
    const code = REJECT_CODES.find((c) => c === v.code);
    if (!code) return;
    await reject.mutateAsync({ version: pitch.version, reason_code: code, comment: v.comment });
    toast.success(t('toasts.rejected'));
    onClose();
  };
  return (
    <ReasonDialog
      open={open}
      onClose={onClose}
      title={t('reject.title')}
      description={t('reject.text')}
      submitLabel={t('reject.submit')}
      codes={REJECT_CODES.map((c) => ({ value: c, label: labels.reject(c) }))}
      initialCode={pitch.flags.some((f) => f === 'duplicate_nearby') ? 'duplicate' : undefined}
      comment={t('reject.comment')}
      pending={reject.isPending}
      onSubmit={submit}
      onError={(e) => stale(e, onClose)}
    />
  );
}
