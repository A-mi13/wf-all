import { useId } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button, Form, Modal, SelectField, useToast } from '../../ui';
import { MODERATION_REASONS, useTeamLabels } from './labels';
import { useClearTeamDescription, useStaleDecision } from './mutations';
import styles from './teams.module.css';

type Team = components['schemas']['AdminTeam'];
type Values = { reason: string };

// «Очистить описание» (спека teams §7.2, Р8): причина из TeamModerationReason, version — карточки на момент открытия
// окна. В окне — описание, которое сотрётся. 200 — тост, окно закрыто, карточка перечитана; устаревшее — тост и
// закрытое окно; self_action и прочее — текст в окне. Закрытое окно не рендерится — при новом открытии форма чистая.
export function ClearDescriptionDialog(props: { team: Team; open: boolean; onClose: () => void }) {
  if (!props.open) return null;
  return <ClearModal {...props} />;
}

function ClearModal({ team, onClose }: { team: Team; onClose: () => void }) {
  const t = useTranslations('teams');
  const labels = useTeamLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const formId = useId();
  const clear = useClearTeamDescription(team.id);
  const form = useForm<Values>({ defaultValues: { reason: '' } });
  const submit = async (v: Values) => {
    const reason = MODERATION_REASONS.find((r) => r === v.reason);
    if (!reason) return;
    await clear.mutateAsync({ reason_code: reason, version: team.version });
    toast.success(t('toasts.cleared'));
    onClose();
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t('clear.title')}
      description={t('clear.text')}
      tone="danger"
      dismissible={!clear.isPending}
      dirty={form.formState.isDirty && !clear.isPending}
      footer={
        <Button type="submit" form={formId} variant="danger" loading={clear.isPending}>
          {t('clear.submit')}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
        {team.description !== null && <p className={styles.quote}>{team.description}</p>}
        <SelectField
          name="reason"
          label={t('reason.label')}
          placeholder={t('reason.choose')}
          options={MODERATION_REASONS.map((r) => ({ value: r, label: labels.reason(r) }))}
          rules={{ required: true }}
        />
      </Form>
    </Modal>
  );
}
