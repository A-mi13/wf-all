import { FormProvider, useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useLeaveGuard } from '../../app/leaveGuard';
import { ConfirmDialog, SelectField, useToast } from '../../ui';
import { MODERATION_REASONS, useTeamLabels } from './labels';
import { useArchiveTeam, useStaleDecision } from './mutations';

type Team = components['schemas']['AdminTeam'];
type Values = { reason: string };

// «В архив» (спека teams §7.2, П9, §3.13): причина и подтверждение названием команды (ConfirmDialog: без точного
// совпадения кнопка неактивна; сервер название не сверяет — это защита от промаха). version — карточки на момент
// открытия окна. Последствия — списком: заявки, приглашения и ссылка закрываются, игроки выходят из состава, вернуть
// нельзя. 200 — тост, окно закрыто, карточка перечитана; устаревшее — тост и закрытое окно; self_action и прочее —
// текст в окне.
export function ArchiveDialog(props: { team: Team; open: boolean; onClose: () => void }) {
  if (!props.open) return null;
  return <ArchiveModal {...props} />;
}

function ArchiveModal({ team, onClose }: { team: Team; onClose: () => void }) {
  const t = useTranslations('teams');
  const ta = useTranslations('actions');
  const labels = useTeamLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const archive = useArchiveTeam(team.id);
  const form = useForm<Values>({ defaultValues: { reason: '' } });
  // Причина — ввод: уход мимо окна (браузерная «Назад», меню) спрашивает; своего dirty у ConfirmDialog нет.
  useLeaveGuard(form.formState.isDirty);
  const submit = (v: Values) => {
    const reason = MODERATION_REASONS.find((r) => r === v.reason);
    if (!reason) return;
    archive.mutate(
      { reason_code: reason, version: team.version },
      {
        onSuccess: () => {
          toast.success(t('toasts.archived'));
          onClose();
        },
        onError: (e) => {
          stale(e, onClose);
        },
      },
    );
  };
  return (
    <ConfirmDialog
      open
      onClose={onClose}
      onConfirm={() => {
        if (archive.isPending) return;
        void form.handleSubmit(submit)();
      }}
      title={t('archive.title', { name: team.name })}
      consequences={[t('archive.requests'), t('archive.members'), t('archive.final')]}
      confirmWord={team.name}
      confirmLabel={ta('archive')}
      note={t('archive.note')}
      loading={archive.isPending}
      error={archive.error}
    >
      {/* поле причины — в диалоге (ConfirmDialog рисует свою форму): контекст react-hook-form */}
      <FormProvider {...form}>
        <SelectField
          name="reason"
          label={t('reason.label')}
          placeholder={t('reason.choose')}
          options={MODERATION_REASONS.map((r) => ({ value: r, label: labels.reason(r) }))}
          rules={{ required: true }}
        />
      </FormProvider>
    </ConfirmDialog>
  );
}
