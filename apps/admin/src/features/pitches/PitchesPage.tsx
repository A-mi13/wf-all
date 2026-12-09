import { useNavigate, useSearch } from '@tanstack/react-router';
import { useTranslations } from 'use-intl';
import { paths } from '../../app/paths';
import { useSession } from '../../app/session';
import { PageHeader, type TabItem, Tabs } from '../../ui';
import { useQueuePhotosAvailable } from './queries';
import { QueueTable } from './QueueTable';
import {
  effectiveSearch,
  KINDS,
  parsePitchesSearch,
  PHOTO_KINDS,
  type PitchesSearch,
} from './search';
import styles from './pitches.module.css';

const ALL = 'all';

// «Площадки» (спека pitches §7.3, §7.4; план pitches Task 11, R14; группа меню «Игроки», право
// pitches.pitches.read — проверяет каркас; на телефоне открыт целиком — не staff.*): вкладки по виду элементов
// очереди (search-параметр tab; без него — вся очередь, как в счётчике меню), под ними — таблица с поиском, чипами
// флага и фильтром города. Хранилище файлов — по странице счётчика (photos_available): без него вкладок фото нет, а
// вкладка фото из адреса не действует. Пока ответа счётчика нет — вкладки фото видны (в проде хранилище есть).
export function PitchesPage() {
  const t = useTranslations('pitches');
  const session = useSession();
  const navigate = useNavigate();
  const raw = parsePitchesSearch(useSearch({ strict: false }));
  const photosAvailable = useQueuePhotosAvailable() ?? true;
  const search = effectiveSearch(raw, photosAvailable);
  if (session.status !== 'active') return null;

  // «Все» — первой (как по умолчанию): на телефоне вкладки не прокручиваются, последняя пряталась за краем (ревью
  // Task 11, m2)
  const tabs: TabItem[] = [
    { value: ALL, label: t('tabs.all') },
    ...KINDS.filter((k) => photosAvailable || !PHOTO_KINDS.includes(k)).map((k) => ({
      value: k,
      label: t(`tabs.${k}`),
    })),
  ];

  // Фильтры — в адрес: replace, чтобы «Назад» не листал каждый щелчок; пустые значения не пишутся.
  const update = (patch: Partial<PitchesSearch>) => {
    const next: PitchesSearch = { ...raw, ...patch };
    for (const k of Object.keys(next) as (keyof PitchesSearch)[]) if (!next[k]) delete next[k];
    void navigate({ to: paths.pitches, search: next, replace: true });
  };

  return (
    <div className={styles.page}>
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <Tabs
        label={t('tabs.label')}
        items={tabs}
        value={search.tab ?? ALL}
        onChange={(v) => update({ tab: KINDS.find((k) => k === v) })}
      >
        <QueueTable
          me={session.me}
          search={search}
          photosAvailable={photosAvailable}
          onChange={update}
          onReset={() =>
            void navigate({ to: paths.pitches, search: { tab: raw.tab }, replace: true })
          }
        />
      </Tabs>
    </div>
  );
}
