import React from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Icon, useStyles2 } from '@grafana/ui';
import { ManifestDiff } from '../../shared/manifest';

/** The changes to review before publishing: what breaks, then what is security-relevant (AUTH-UI-02). */
export function ReviewChanges({ diff }: { diff: ManifestDiff }) {
  return (
    <>
      <Changes title="Breaking for existing connections" items={diff.breaking} />
      <Changes title="Security-relevant" items={diff.security} />
    </>
  );
}

function Changes({ title, items }: { title: string; items: string[] }) {
  const s = useStyles2(getStyles);
  const id = React.useId();
  if (items.length === 0) {
    return null;
  }
  return (
    <>
      <p id={id}>
        <Icon name="exclamation-triangle" className={s.icon} aria-hidden /> <strong>{title}</strong>
      </p>
      <ul className={s.list} aria-labelledby={id}>
        {items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  icon: css({ color: theme.colors.warning.text }),
  list: css({ paddingLeft: theme.spacing(3), marginBottom: theme.spacing(2), overflowWrap: 'anywhere' }),
});
