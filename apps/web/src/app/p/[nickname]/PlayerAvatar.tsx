// Стандартный аватар карточки — иконка `avatar` из @wf/icons (дорисованная, design/README.md), пока нет пака
// аватаров. Цвет — классами по роли слоя (правило frontend.md), толщина — данными пакета (сетка 48, OPTICAL 48 = 1).
import { ICONS, type IconLayer } from '@wf/icons';
import s from './card.module.css';

const ROLE: Partial<Record<IconLayer['role'], string>> = {
  object: s.iconObject,
  detail: s.iconDetail,
  accent: s.iconAccent,
};

export function PlayerAvatar() {
  const def = ICONS.avatar;
  return (
    <span className={s.avatar} aria-hidden="true">
      <svg viewBox={def.viewBox} className={s.avatarIcon} focusable="false">
        {def.layers.map((l, i) => {
          const stroke = l.paint === 'stroke';
          return (
            <path
              key={i}
              d={l.d}
              className={`${ROLE[l.role] ?? s.iconObject} ${stroke ? s.iconStroke : s.iconFill}`}
              fill={stroke ? 'none' : undefined}
              strokeWidth={stroke ? l.width : undefined}
              opacity={l.opacity}
            />
          );
        })}
      </svg>
    </span>
  );
}
