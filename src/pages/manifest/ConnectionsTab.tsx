import React from 'react';
import { Button, EmptyState, LinkButton, Stack, TextLink } from '@grafana/ui';
import { AUTH_LABELS, AuthType, Manifest, resolveBaseUrl } from '../../shared/manifest';
import { Connection, connectionSettingsUrl, exploreUrl } from '../../shared/registry';
import { usePageStyles } from '../../components/shared';

/** Connections that follow this manifest. */
export function ConnectionsTab({
  manifest,
  connections,
  onNew,
}: {
  manifest?: Manifest;
  connections: Connection[];
  /** Absent when the user can't create connections. */
  onNew?: () => void;
}) {
  const s = usePageStyles();
  if (connections.length === 0) {
    return (
      <EmptyState
        variant="call-to-action"
        message="No connections use this manifest yet"
        button={
          onNew && (
            <Button icon="plus" disabled={!manifest} onClick={onNew}>
              New connection
            </Button>
          )
        }
      >
        {!manifest
          ? 'Publish the manifest first.'
          : onNew
            ? 'Create one per environment or account, each with its own credentials.'
            : 'Ask an administrator to create one.'}
      </EmptyState>
    );
  }
  return (
    <Stack direction="column" gap={2}>
      <Stack justifyContent="space-between" alignItems="center">
        <span className={s.muted}>
          All connections run the published manifest. Publishing updates them within about 30 seconds.
        </span>
        {onNew && (
          <Button icon="plus" variant="secondary" onClick={onNew}>
            New connection
          </Button>
        )}
      </Stack>
      <table className={s.table}>
        <thead>
          <tr>
            <th>Connection</th>
            <th>Calls</th>
            <th>Auth</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {connections.map((c) => (
            <tr key={c.uid}>
              <td>
                <TextLink href={connectionSettingsUrl(c.uid)}>{c.name}</TextLink>
              </td>
              <td className={s.mono}>{manifest ? resolveBaseUrl(manifest, c.url, c.config) || '—' : '—'}</td>
              <td className={s.nowrap}>{AUTH_LABELS[(c.authType ?? 'none') as AuthType] ?? c.authType}</td>
              <td>
                <Stack gap={1} justifyContent="flex-end">
                  <LinkButton size="sm" variant="secondary" fill="text" icon="cog" href={connectionSettingsUrl(c.uid)}>
                    Configure
                  </LinkButton>
                  <LinkButton size="sm" variant="secondary" fill="text" icon="compass" href={exploreUrl(c.uid)}>
                    Explore
                  </LinkButton>
                </Stack>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Stack>
  );
}
