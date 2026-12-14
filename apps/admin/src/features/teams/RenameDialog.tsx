import { useId } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button, Form, Modal, SelectField, TextField, useToast } from '../../ui';
import { MODERATION_REASONS, useTeamLabels } from './labels';
import { useForceRenameTeam, useStaleDecision } from './mutations';

type Team = components['schemas']['AdminTeam'];
type Values = { name: string; reason: string };

// Название — 2–40 символов (AdminTeamForceRename; сервер считает символы хранимой формы — кодовые точки, не UTF-16).
export const NAME_MIN = 2;
export const NAME_MAX = 40;
const length = (v: string) => [...v.trim()].length;

// «Переименовать» принудительно (спека teams §7.2, Р8, R16): новое название (без пробелов по краям), причина, version
// — карточки на момент открытия окна. Лимит 90 дней к модератору не применяется; прежний адрес остаётся в истории.
// 200 — тост, окно закрыто, карточка перечитана; устаревшее — тост и закрытое окно; name_taken, self_action, правила
// поля (validation.failed body.name) — текст в окне.
export function RenameDialog(props: { team: Team; open: boolean; onClose: () => void }) {
  if (!props.open) return null;
  return <RenameModal {...props} />;
}

function RenameModal({ team, onClose }: { team: Team; onClose: () => void }) {
  const t = useTranslations('teams');
  const labels = useTeamLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const formId = useId();
  const rename = useForceRenameTeam(team.id);
  const form = useForm<Values>({ defaultValues: { name: '', reason: '' } });
  const submit = async (v: Values) => {
    const reason = MODERATION_REASONS.find((r) => r === v.reason);
    if (!reason) return;
    await rename.mutateAsync({ name: v.name.trim(), reason_code: reason, version: team.version });
    toast.success(t('toasts.renamed'));
    onClose();
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t('rename.title')}
      description={t('rename.text', { name: team.name })}
      dismissible={!rename.isPending}
      dirty={form.formState.isDirty && !rename.isPending}
      footer={
        <Button type="submit" form={formId} loading={rename.isPending}>
          {t('rename.submit')}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
        <TextField
          name="name"
          label={t('rename.name')}
          hint={t('rename.hint', { min: NAME_MIN, max: NAME_MAX })}
          autoComplete="off"
          rules={{
            required: true,
            validate: {
              minLength: (v: string) => length(v) >= NAME_MIN,
              maxLength: (v: string) => length(v) <= NAME_MAX,
            },
          }}
        />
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
