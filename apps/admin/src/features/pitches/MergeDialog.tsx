import { useId, useState } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button, Form, Modal, SearchBox, SelectField, TextField } from '../../ui';
import { normalizeName } from './decisions';
import { MERGE_REASONS, useDecisionLabels } from './labels';
import { COMMENT_MAX, useMergePitch, useStaleDecision } from './mutations';
import { usePitch, usePitchSearch } from './queries';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];
type Values = { target: string; confirm: string; reason: string; comment: string };

// «Объединить с существующей» (спека pitches §3.10, §7.3; mergePitch): дубль — поле карточки (версия — та, что была
// при открытии окна), основное — опубликованное поле того же города: из похожих рядом или поиском по названию (версия
// — из его карточки); ввод названия дубля (без совпадения на клиенте кнопка неактивна, сервер всё равно сверяет),
// причина (other — комментарий обязателен), комментарий. Право «вдвоём»: ответ 202 — итог в окне «Запрос отправлен
// второму сотруднику». Отказы: устаревшее — тост и закрытое окно, confirm_mismatch, merge_invalid — текст в окне.
// initialTarget — «Объединить с этой» у похожего; undefined — окно закрыто, '' — открыто без выбора.
export function MergeDialog({
  pitch,
  initialTarget,
  onClose,
}: {
  pitch: Pitch;
  initialTarget: string | undefined;
  onClose: () => void;
}) {
  if (initialTarget === undefined) return null;
  return <MergeModal pitch={pitch} initialTarget={initialTarget} onClose={onClose} />;
}

function MergeModal({
  pitch,
  initialTarget,
  onClose,
}: {
  pitch: Pitch;
  initialTarget: string;
  onClose: () => void;
}) {
  const t = useTranslations('pitches.merge');
  const ta = useTranslations('actions');
  const labels = useDecisionLabels();
  const stale = useStaleDecision();
  const formId = useId();
  // версия дубля — на момент открытия окна: карточка могла перечитаться
  const [source] = useState(pitch);
  const merge = useMergePitch(source.id);
  const [q, setQ] = useState('');
  const found = usePitchSearch(source.city_id, q);
  const form = useForm<Values>({
    defaultValues: { target: initialTarget, confirm: '', reason: 'duplicate', comment: '' },
  });
  const [target, confirm, reason, comment] = useWatch({
    control: form.control,
    name: ['target', 'confirm', 'reason', 'comment'],
  });
  const targetCard = usePitch(target, target !== '');
  const targetVersion =
    targetCard.data?.id === target && targetCard.data.status === 'published'
      ? targetCard.data.version
      : undefined;
  const expected = normalizeName(source.name);
  const ready =
    targetVersion !== undefined &&
    expected !== '' &&
    normalizeName(confirm) === expected &&
    (reason !== 'other' || comment.trim() !== '');

  const similar = source.similar
    .filter((s) => s.status === 'published' && s.id !== source.id)
    .map((s) => ({
      value: s.id,
      label: t('similar_option', { name: s.name, distance: s.distance_m }),
    }));
  const results = (found.data?.items ?? [])
    .filter((p) => p.id !== source.id && !similar.some((s) => s.value === p.id))
    .map((p) => ({ value: p.id, label: t('search_option', { name: p.name, address: p.address }) }));
  const chosen =
    target !== '' &&
    targetCard.data?.id === target &&
    !similar.some((s) => s.value === target) &&
    !results.some((r) => r.value === target)
      ? [{ value: target, label: targetCard.data.name }]
      : [];

  const submit = async (v: Values) => {
    const code = MERGE_REASONS.find((c) => c === v.reason);
    if (!code || targetVersion === undefined) return;
    await merge.mutateAsync({
      into_pitch_id: v.target,
      source_version: source.version,
      target_version: targetVersion,
      confirm: v.confirm,
      reason_code: code,
      comment: v.comment,
    });
  };

  if (merge.isSuccess)
    return (
      <Modal
        open
        onClose={onClose}
        title={t('title')}
        footer={<Button onClick={onClose}>{ta('close')}</Button>}
      >
        <div role="status" className={styles.sent}>
          <p className={styles.sentTitle}>{t('sent_title')}</p>
          <p className={styles.text}>{t('sent_text')}</p>
        </div>
      </Modal>
    );

  return (
    <Modal
      open
      onClose={onClose}
      title={t('title')}
      description={t('text', { name: source.name })}
      tone="danger"
      dismissible={!merge.isPending}
      dirty={form.formState.isDirty && !merge.isPending}
      footer={
        <Button
          type="submit"
          form={formId}
          variant="danger"
          loading={merge.isPending}
          disabled={!ready && !merge.isPending}
        >
          {ta('submitForApproval')}
        </Button>
      }
    >
      <div className={styles.dialogStack}>
        <SearchBox value={q} onChange={setQ} placeholder={t('search')} />
        <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
          <SelectField
            name="target"
            label={t('target')}
            placeholder={t('target_choose')}
            options={[...similar, ...results, ...chosen]}
            rules={{ required: true }}
          />
          <TextField
            name="confirm"
            label={t('confirm', { name: source.name })}
            hint={expected === '' ? t('rename_first') : undefined}
            autoComplete="off"
            maxLength={320}
          />
          <SelectField
            name="reason"
            label={t('reason')}
            options={MERGE_REASONS.map((c) => ({ value: c, label: labels.merge(c) }))}
            rules={{ required: true }}
          />
          <TextField
            name="comment"
            label={t('comment')}
            hint={reason === 'other' ? t('comment_required') : undefined}
            autoComplete="off"
            maxLength={COMMENT_MAX}
            rules={{ maxLength: COMMENT_MAX }}
          />
        </Form>
      </div>
    </Modal>
  );
}
