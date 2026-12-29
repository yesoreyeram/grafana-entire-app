import React, { useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Badge, Button, Icon, Stack, useStyles2 } from '@grafana/ui';
import { Manifest } from '../../shared/manifest';
import { ChangeSummary, RegistryEntry } from '../../shared/registry';
import { timeAgo, usePageStyles } from '../../components/shared';

/** How many changes a revision lists before "Show more". */
export const VISIBLE_CHANGES = 3;

/**
 * Published revisions, newest first, each with what it changed (AUD-FR-01). Restoring loads one into the editor;
 * nothing changes until it is published. Without `onRestore` (read-only users) the table has no actions.
 */
export function HistoryTab({
  entry,
  onRestore,
  onDelete,
}: {
  entry: RegistryEntry;
  onRestore?: (m: Manifest) => void;
  onDelete?: () => void;
}) {
  const s = usePageStyles();
  const revisions = [...(entry.current ? [entry.current] : []), ...entry.history];
  return (
    <Stack direction="column" gap={2}>
      <span className={s.muted}>
        The last {revisions.length} published revisions, kept for audit and rollback. Connections always run the current
        one.
      </span>
      <table className={s.table}>
        <thead>
          <tr>
            <th>Revision</th>
            <th>Published</th>
            <th>By</th>
            <th>Changes</th>
            <th>Queries</th>
            {onRestore && <th />}
          </tr>
        </thead>
        <tbody>
          {revisions.map((r, i) => (
            <tr key={r.revision}>
              <td className={s.nowrap}>
                <Stack gap={1} alignItems="center">
                  rev {r.revision}
                  {i === 0 && entry.current && <Badge color="green" text="Current" />}
                </Stack>
              </td>
              <td className={s.nowrap} title={r.publishedAt}>
                {timeAgo(r.publishedAt)}
              </td>
              <td>{r.publishedBy ?? '—'}</td>
              <td>
                <RevisionChanges summary={r.summary} />
              </td>
              <td>{r.manifest.queries.length}</td>
              {onRestore && (
                <td style={{ textAlign: 'right' }}>
                  <Button
                    size="sm"
                    variant="secondary"
                    fill="text"
                    icon="history"
                    onClick={() => onRestore(r.manifest)}
                  >
                    {i === 0 ? 'Load into editor' : 'Restore'}
                  </Button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
      {onDelete && (
        <div>
          <Button variant="destructive" fill="outline" icon="trash-alt" onClick={onDelete}>
            Delete manifest
          </Button>
        </div>
      )}
    </Stack>
  );
}

/** How breaking and security-relevant changes are announced, in place of their icon. */
const BREAKING = 'Breaking change: ';
const SECURITY = 'Security-relevant change: ';

/** A revision's change summary: breaking, then security-relevant changes, marked, then the rest; long lists fold. */
export function RevisionChanges({ summary }: { summary?: ChangeSummary }) {
  const s = useStyles2(getStyles);
  const page = usePageStyles();
  const [expanded, setExpanded] = useState(false);
  if (!summary) {
    return (
      <span className={page.muted} title="Published before change summaries were recorded">
        Not recorded
      </span>
    );
  }
  const items = [
    ...summary.breaking.map((text) => ({ text, mark: BREAKING })),
    ...(summary.security ?? []).map((text) => ({ text, mark: SECURITY })),
    ...summary.changes.map((text) => ({ text, mark: undefined })),
  ];
  if (items.length === 0) {
    return <span className={page.muted}>No changes</span>;
  }
  const shown = expanded ? items : items.slice(0, VISIBLE_CHANGES);
  const hidden = items.length - shown.length;
  return (
    <Stack direction="column" gap={0.5} alignItems="flex-start">
      <ul className={s.list} aria-label="Changes in this revision">
        {shown.map((item, i) => (
          <li key={i} className={item.mark && s.marked}>
            {item.mark && <Icon name="exclamation-triangle" size="sm" aria-hidden />}
            <span>
              {item.mark && <span className={s.visuallyHidden}>{item.mark}</span>}
              {item.text}
            </span>
          </li>
        ))}
      </ul>
      {items.length > VISIBLE_CHANGES && (
        <Button size="sm" variant="secondary" fill="text" onClick={() => setExpanded(!expanded)}>
          {expanded ? 'Show less' : `Show ${hidden} more`}
        </Button>
      )}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  list: css({
    listStyle: 'none',
    margin: 0,
    padding: 0,
    fontSize: theme.typography.bodySmall.fontSize,
    overflowWrap: 'anywhere',
    li: { display: 'flex', gap: theme.spacing(0.5), alignItems: 'baseline' },
  }),
  marked: css({ color: theme.colors.warning.text }),
  // Read by screen readers in place of the warning icon.
  visuallyHidden: css({
    position: 'absolute',
    width: 1,
    height: 1,
    overflow: 'hidden',
    clipPath: 'inset(50%)',
    whiteSpace: 'nowrap',
  }),
});
