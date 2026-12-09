import { useId } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useCan } from '../../app/session';
import {
  Button,
  CheckboxField,
  Form,
  Modal,
  MultiSelectField,
  SelectField,
  TextField,
  useToast,
} from '../../ui';
import { CURRENCIES } from '../geo/currencies';
import { useGeoDistricts } from '../geo/queries';
import { majorToMinor, minorToMajor } from './decisions';
import { usePitchLabels } from './labels';
import { type PitchPatch, useStaleDecision, useUpdatePitch } from './mutations';

type Pitch = components['schemas']['AdminPitch'];
type Surface = components['schemas']['PitchSurface'];
type Kind = components['schemas']['PitchKind'];
type Format = components['schemas']['MatchFormat'];

const SURFACES: readonly Surface[] = [
  'artificial',
  'natural',
  'ground',
  'parquet',
  'asphalt',
  'sand',
  'rubber',
  'sport_floor',
];
const KINDS: readonly Kind[] = ['outdoor', 'indoor', 'covered'];
const FORMATS: readonly Format[] = ['5x5', '6x6', '7x7', '8x8', '9x9', '11x11'];
const FLAGS = ['has_lighting', 'has_changing_rooms', 'has_parking', 'bookable', 'free'] as const;

// Пределы полей (спека pitches §11.1, после нормализации — сервер сверяет сам)
const NAME_MAX = 80;
const ADDRESS_MAX = 200;
const NOTE_MAX = 300;

type Values = {
  name: string;
  address: string;
  lat: string;
  lon: string;
  district: string;
  surface: string;
  kind: string;
  formats: string[];
  has_lighting: boolean;
  has_changing_rooms: boolean;
  has_parking: boolean;
  bookable: boolean;
  free: boolean;
  price: string;
  note: string;
};

const sameSet = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length && a.every((x) => b.includes(x));
const coord = (v: string, max: number) => {
  const n = Number(v.trim().replace(',', '.'));
  return v.trim() !== '' && Number.isFinite(n) && Math.abs(n) <= max ? n : undefined;
};

// Правка поля модератором (спека pitches §3.8; updatePitchAdmin): любые поля §3.3, кроме города; уходят версия
// карточки, открытой при нажатии «Изменить», и только изменённые поля (null — очистить район, цену, заметку). Цена — в
// единицах валюты страны города (city_currency: в ней сервер сохранит новую цену; есть и у бесплатного поля без цены);
// её нет в списке сборки — поля цены нет. Цена в прежней валюте страны (currency ≠ city_currency) в поле не
// подставляется и, пока поле не тронуто, не уходит. Район — из справочника города при geo.cities.read, иначе не
// меняется. Ответ 200 — тост, окно закрыто, карточка перечитана; устаревшее — тост; правила полей (422 по
// body.<поле>) — у полей.
export function EditDialog({
  pitch,
  open,
  onClose,
}: {
  pitch: Pitch;
  open: boolean;
  onClose: () => void;
}) {
  if (!open) return null;
  return <EditModal pitch={pitch} onClose={onClose} />;
}

function EditModal({ pitch: p, onClose }: { pitch: Pitch; onClose: () => void }) {
  const t = useTranslations('pitches');
  const ta = useTranslations('actions');
  const labels = usePitchLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const update = useUpdatePitch(p.id);
  const formId = useId();
  const exponent = CURRENCIES.find((c) => c.code === p.city_currency)?.exponent;
  const ownPrice = p.currency === null || p.currency === p.city_currency;
  const canDistricts = useCan('geo.cities.read', p.city_id);
  const form = useForm<Values>({
    defaultValues: {
      name: p.name,
      address: p.address,
      lat: String(p.location.lat),
      lon: String(p.location.lon),
      district: p.district?.id ?? '',
      surface: p.surface,
      kind: p.kind,
      formats: [...p.formats],
      has_lighting: p.has_lighting,
      has_changing_rooms: p.has_changing_rooms,
      has_parking: p.has_parking,
      bookable: p.bookable,
      free: p.free,
      price:
        p.price_per_hour_minor !== null && exponent !== undefined && ownPrice
          ? minorToMajor(p.price_per_hour_minor, exponent)
          : '',
      note: p.note ?? '',
    },
  });
  const free = useWatch({ control: form.control, name: 'free' });
  const { isDirty, dirtyFields } = form.formState;

  const patch = (v: Values): PitchPatch => {
    const out: PitchPatch = { version: p.version };
    if (v.name.trim() !== p.name) out.name = v.name.trim();
    if (v.address.trim() !== p.address) out.address = v.address.trim();
    const [lat, lon] = [coord(v.lat, 90), coord(v.lon, 180)];
    if (
      lat !== undefined &&
      lon !== undefined &&
      (lat !== p.location.lat || lon !== p.location.lon)
    )
      out.location = { lat, lon };
    if (canDistricts && (v.district || null) !== (p.district?.id ?? null))
      out.district_id = v.district || null;
    const surface = SURFACES.find((s) => s === v.surface);
    if (surface && surface !== p.surface) out.surface = surface;
    const kind = KINDS.find((k) => k === v.kind);
    if (kind && kind !== p.kind) out.kind = kind;
    const formats = FORMATS.filter((f) => v.formats.includes(f));
    if (!sameSet(formats, p.formats)) out.formats = formats;
    for (const k of FLAGS) if (v[k] !== p[k]) out[k] = v[k];
    if (exponent !== undefined) {
      // нетронутое поле — прежняя цена (и в прежней валюте страны, которой в поле нет); бесплатное — без цены (§3.3)
      let price: number | null | undefined = p.price_per_hour_minor;
      if (v.free) price = null;
      else if (dirtyFields.price)
        price = v.price.trim() === '' ? null : majorToMinor(v.price, exponent);
      if (price !== undefined && price !== p.price_per_hour_minor) out.price_per_hour_minor = price;
    }
    const note = v.note.trim() || null;
    if (note !== p.note) out.note = note;
    return out;
  };

  const submit = async (v: Values) => {
    const body = patch(v);
    // только версия — менять нечего (например, дописали одни пробелы): окно закрывается без запроса и без тоста —
    // «сохранено» говорит только успешный запрос (как «Страны»: без изменений — закрыть)
    if (Object.keys(body).length > 1) {
      await update.mutateAsync(body);
      toast.success(t('toasts.updated'));
    }
    onClose();
  };

  return (
    <Modal
      open
      onClose={onClose}
      title={t('edit.title')}
      description={t('edit.text')}
      dismissible={!update.isPending}
      dirty={isDirty && !update.isPending}
      footer={
        <Button
          type="submit"
          form={formId}
          loading={update.isPending}
          disabled={!isDirty && !update.isPending}
        >
          {ta('save')}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
        <TextField
          name="name"
          label={t('fields.name')}
          autoComplete="off"
          maxLength={NAME_MAX * 4}
          rules={{ validate: { required: (v: string) => v.trim() !== '' } }}
        />
        <TextField
          name="address"
          label={t('fields.address')}
          autoComplete="off"
          maxLength={ADDRESS_MAX * 4}
          rules={{ validate: { required: (v: string) => v.trim() !== '' } }}
        />
        <TextField
          name="lat"
          label={t('edit.lat')}
          inputMode="decimal"
          autoComplete="off"
          rules={{ validate: { format: (v: string) => coord(v, 90) !== undefined } }}
        />
        <TextField
          name="lon"
          label={t('edit.lon')}
          inputMode="decimal"
          autoComplete="off"
          rules={{ validate: { format: (v: string) => coord(v, 180) !== undefined } }}
        />
        {canDistricts && <DistrictField cityId={p.city_id} current={p.district} />}
        <SelectField
          name="surface"
          label={t('fields.surface')}
          options={SURFACES.map((s) => ({ value: s, label: labels.surface(s) }))}
          rules={{ required: true }}
        />
        <SelectField
          name="kind"
          label={t('fields.kind')}
          options={KINDS.map((k) => ({ value: k, label: labels.kind(k) }))}
          rules={{ required: true }}
        />
        <MultiSelectField
          name="formats"
          label={t('fields.formats')}
          options={FORMATS.map((f) => ({ value: f, label: labels.format(f) }))}
          rules={{ validate: { required: (v: string[]) => v.length > 0 } }}
        />
        <CheckboxField name="has_lighting" label={t('fields.has_lighting')} />
        <CheckboxField name="has_changing_rooms" label={t('fields.has_changing_rooms')} />
        <CheckboxField name="has_parking" label={t('fields.has_parking')} />
        <CheckboxField name="bookable" label={t('fields.bookable')} />
        <CheckboxField name="free" label={t('fields.free')} />
        {!free && exponent !== undefined && (
          <TextField
            name="price"
            label={t('edit.price', { currency: p.city_currency })}
            inputMode="decimal"
            autoComplete="off"
            rules={{
              validate: {
                format: (v: string) => v.trim() === '' || majorToMinor(v, exponent) !== undefined,
              },
            }}
          />
        )}
        <TextField
          name="note"
          label={t('fields.note')}
          autoComplete="off"
          maxLength={NOTE_MAX * 4}
        />
      </Form>
    </Modal>
  );
}

// Район — действующие районы города и текущий (даже архивный: не теряется молча); «Без района» — убрать.
function DistrictField({ cityId, current }: { cityId: string; current: Pitch['district'] }) {
  const t = useTranslations('pitches');
  const districts = useGeoDistricts(cityId);
  const live = (districts.data?.items ?? []).filter(
    (d) => d.archived_at === null || d.id === current?.id,
  );
  const options = [
    { value: '', label: t('edit.district_none') },
    ...(current && !live.some((d) => d.id === current.id)
      ? [{ value: current.id, label: current.name }]
      : []),
    ...live.map((d) => ({ value: d.id, label: d.name })),
  ];
  return <SelectField name="district" label={t('fields.district_id')} options={options} />;
}
