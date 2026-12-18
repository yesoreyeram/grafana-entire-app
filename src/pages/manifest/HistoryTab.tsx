import React from 'react';
import { Badge, Button, Stack } from '@grafana/ui';
import { Manifest } from '../../shared/manifest';
import { RegistryEntry } from '../../shared/registry';
import { timeAgo, usePageStyles } from '../../components/shared';

/**
 * Published revisions, newest first. Restoring loads one into the editor; nothing changes until it is published.
 * Without `onRestore` (read-only users) the table has no actions.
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
            <th>Queries</th>
            {onRestore && <th />}
          </tr>
        </thead>
        <tbody>
          {revisions.map((r, i) => (
            <tr key={r.revision}>
              <td>
                <Stack gap={1} alignItems="center">
                  rev {r.revision}
                  {i === 0 && entry.current && <Badge color="green" text="Current" />}
                </Stack>
              </td>
              <td title={r.publishedAt}>{timeAgo(r.publishedAt)}</td>
              <td>{r.publishedBy ?? '—'}</td>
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
