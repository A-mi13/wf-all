import type { ReactNode, Ref } from 'react';
import { cx } from '../cx';
import styles from './PageHeader.module.css';

// Шапка страницы раздела (макет 07): заголовок — единственный h1 страницы, подзаголовок, справа —
// действия и чипы состояния («2ФА включена»). entity — страница сущности (город): заголовок — цель перехода
// «список → карточка» (view-transition-name: wf-entity, спека UI-фундамента §4.15). titleRef — заголовок как цель
// программного фокуса (tabIndex -1, без рамки): экран ставит на него фокус, когда прежний пропал вместе с диалогом.
export function PageHeader({
  title,
  subtitle,
  actions,
  entity = false,
  titleRef,
}: {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  entity?: boolean;
  titleRef?: Ref<HTMLHeadingElement>;
}) {
  return (
    <header className={styles.header}>
      <div className={styles.text}>
        <h1
          ref={titleRef}
          tabIndex={titleRef ? -1 : undefined}
          className={cx(styles.title, entity && styles.vtTarget)}
        >
          {title}
        </h1>
        {subtitle && <p className={styles.subtitle}>{subtitle}</p>}
      </div>
      {actions && <div className={styles.actions}>{actions}</div>}
    </header>
  );
}
