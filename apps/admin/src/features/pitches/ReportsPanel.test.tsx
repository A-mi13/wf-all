import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OWN } from '../../test/me';
import {
  adminPitch,
  meModPitches,
  mePitches,
  PHOTO_ID,
  PHOTO_REPORTS_READ,
  photoReport,
  PITCH_ID,
  pitchesServer,
  pitchPhoto,
} from '../../test/pitches';
import { staffServer } from '../../test/staff';
import { newestReport } from './decisions';

// «Оставить» фото по жалобам (спека pitches §3.5.2, §7.3; план pitches Task 12): reported_until — created_at самой
// новой ПОКАЗАННОЙ жалобы, строкой как пришла (микросекунды timestamptz; через Date граница отрезала бы показанную
// жалобу, поданную в ту же миллисекунду позже); без права комментариев жалоб списка нет — «Оставить» нет.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const REPORTS = [
  photoReport({ created_at: '2026-12-04T09:15:42.123456Z' }),
  // та же миллисекунда, микросекундой позже — самая новая
  photoReport({
    reason_code: 'other',
    comment: 'Это не та коробка',
    created_at: '2026-12-04T09:15:42.123457Z',
  }),
  photoReport({ reason_code: 'offensive', comment: null, created_at: '2026-12-04T09:15:42Z' }),
];

function setup(me = mePitches) {
  staffServer();
  const pitches = pitchesServer({
    pitches: [
      adminPitch({
        status: 'published',
        flags: [],
        photos: [pitchPhoto({ reviewed_at: '2026-12-04T08:00:00Z' })],
      }),
    ],
    reports: { [PHOTO_ID]: REPORTS },
    scope: me === mePitches ? undefined : [CITY_OWN],
  });
  renderApp(`/pitches/${PITCH_ID}`, { me });
  return { ...pitches, user: userEvent.setup() };
}

const panel = () => screen.findByRole('region', { name: 'Жалобы на фото от misha_gk' });

test('reported_until — наибольший created_at показанных, строка с микросекундами без потерь', async () => {
  const { seen, user } = setup();
  const p = await panel();
  expect(p).toHaveTextContent('Это не та коробка');
  await user.click(within(p).getByRole('button', { name: 'Оставить фото, закрыть жалобы' }));
  await waitFor(() => expect(seen.decisions).toHaveLength(1));
  expect(seen.decisions[0]).toMatchObject({
    op: 'dismiss',
    id: PITCH_ID,
    photoId: PHOTO_ID,
    body: { reported_until: '2026-12-04T09:15:42.123457Z' },
  });
  expect(await screen.findByText('Фото оставлено, жалобы закрыты')).toBeInTheDocument();
  // жалобы перечитаны: закрытые ушли
  await waitFor(() =>
    expect(screen.queryByRole('region', { name: 'Жалобы на фото от misha_gk' })).toBeNull(),
  );
});

test('модератор без права комментариев жалоб — жалоб не запрашивает, «Оставить» нет, «Снять» есть', async () => {
  const permissions = { ...meModPitches.permissions };
  delete permissions[PHOTO_REPORTS_READ];
  const { seen } = setup({ ...meModPitches, permissions });
  expect(await screen.findByRole('button', { name: 'Снять фото от misha_gk' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Оставить фото, закрыть жалобы' })).toBeNull();
  expect(seen.reports).toEqual([]);
});

test('newestReport: смещение и доля разной длины сравниваются как время, возвращается исходная строка', () => {
  expect(
    newestReport([
      { created_at: '2026-12-04T12:15:42.9Z' },
      { created_at: '2026-12-04T15:15:42.95+03:00' },
      { created_at: '2026-12-04T12:15:42.900001Z' },
    ]),
  ).toBe('2026-12-04T15:15:42.95+03:00');
  expect(newestReport([{ created_at: '2026-12-04T12:15:42Z' }])).toBe('2026-12-04T12:15:42Z');
  expect(newestReport([])).toBeUndefined();
});
