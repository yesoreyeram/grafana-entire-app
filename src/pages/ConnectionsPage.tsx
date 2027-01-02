import React, { useState } from 'react';
import { locationService, PluginPage } from '@grafana/runtime';
import {
  Alert,
  Badge,
  Button,
  Combobox,
  EmptyState,
  Icon,
  Input,
  LinkButton,
  LoadingPlaceholder,
  Stack,
  TextLink,
} from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { AUTH_LABELS, AuthType, Manifest, resolveBaseUrl, resolveSqlTarget } from '../shared/manifest';
import { Connection, connectionSettingsUrl, createConnection, exploreUrl } from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';
import { NewConnectionModal, usePageStyles } from '../components/shared';
import { usePermissions } from '../shared/permissions';

/** What a connection calls: the database of a sql connection, the base URL of an http one. */
export function connectionTarget(m: Manifest, c: Connection) {
  if (m.kind === 'sql' && m.driver) {
    return resolveSqlTarget(m.driver, c.sql);
  }
  return resolveBaseUrl(m, c.url, c.config);
}

/** How a connection signs in: the database user of a sql connection, the auth type of an http one. */
export function connectionAuth(m: Manifest | undefined, c: Connection) {
  if (m?.kind === 'sql') {
    return c.sql?.username ? `User ${c.sql.username}` : '—';
  }
  return AUTH_LABELS[(c.authType ?? 'none') as AuthType] ?? c.authType;
}

/** Every connection (datasource) and the manifest it follows. */
function ConnectionsPage() {
  const s = usePageStyles();
  const { registry, connections, registryError, connectionsError, loading } = useRegistry();
  const [search, setSearch] = useState('');
  const [manifestFilter, setManifestFilter] = useState<string>();
  const [creating, setCreating] = useState(false);
  const { canCreateConnections } = usePermissions();

  const names = Object.keys(registry?.manifests ?? {}).filter((n) => registry?.manifests[n].current);
  const rows = connections.filter(
    (c) =>
      (!manifestFilter || c.manifest === manifestFilter) &&
      `${c.name} ${c.manifest ?? ''}`.toLowerCase().includes(search.toLowerCase())
  );

  return (
    <PluginPage
      actions={
        canCreateConnections && (
          <Button icon="plus" disabled={names.length === 0} onClick={() => setCreating(true)}>
            New connection
          </Button>
        )
      }
    >
      <p className={s.intro}>
        Connections are datasources. Each has its own URL, credentials and permissions, and follows one manifest: use
        them in panels, alerts and Explore like any other datasource.
      </p>
      {registryError && <Alert title="Could not load the registry">{registryError}</Alert>}
      {connectionsError && <Alert title="Could not load connections">{connectionsError}</Alert>}
      {loading && !registry && <LoadingPlaceholder text="Loading connections" />}

      {registry && !connectionsError && connections.length === 0 ? (
        <EmptyState
          variant="call-to-action"
          message="No connections yet"
          button={
            !canCreateConnections ? undefined : names.length > 0 ? (
              <Button icon="plus" onClick={() => setCreating(true)}>
                New connection
              </Button>
            ) : (
              <LinkButton icon="file-alt" href={prefixRoute(ROUTES.Manifests)}>
                Go to manifests
              </LinkButton>
            )
          }
        >
          {canCreateConnections
            ? 'Create a connection from a published manifest.'
            : 'Ask an administrator to create a connection from a published manifest.'}
        </EmptyState>
      ) : (
        registry && (
          <>
            <div className={s.toolbar}>
              <Input
                width={40}
                prefix={<Icon name="search" />}
                aria-label="Search connections"
                placeholder="Search connections"
                value={search}
                onChange={(e) => setSearch(e.currentTarget.value)}
              />
              <Combobox
                aria-label="Filter by manifest"
                width={30}
                isClearable
                placeholder="All manifests"
                options={names.map((n) => ({ label: n, value: n }))}
                value={manifestFilter ?? null}
                onChange={(o) => setManifestFilter(o?.value)}
              />
            </div>
            <table className={s.table}>
              <thead>
                <tr>
                  <th>Connection</th>
                  <th>Manifest</th>
                  <th>Calls</th>
                  <th>Auth</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((c) => {
                  const entry = c.manifest ? registry.manifests[c.manifest] : undefined;
                  const m = entry?.current?.manifest;
                  return (
                    <tr key={c.uid}>
                      <td>
                        <TextLink href={connectionSettingsUrl(c.uid)}>{c.name}</TextLink>
                      </td>
                      <td>
                        {m ? (
                          <TextLink href={prefixRoute(`${ROUTES.Manifests}/${c.manifest}`)}>{c.manifest!}</TextLink>
                        ) : (
                          <Badge
                            color="red"
                            icon="exclamation-triangle"
                            text={c.manifest ? `${c.manifest} (missing)` : 'No manifest'}
                          />
                        )}
                      </td>
                      <td className={s.mono}>{(m && connectionTarget(m, c)) || '—'}</td>
                      <td className={s.nowrap}>{connectionAuth(m, c)}</td>
                      <td>
                        <Stack gap={1} justifyContent="flex-end">
                          <LinkButton
                            size="sm"
                            variant="secondary"
                            fill="text"
                            icon="cog"
                            href={connectionSettingsUrl(c.uid)}
                          >
                            Configure
                          </LinkButton>
                          <LinkButton size="sm" variant="secondary" fill="text" icon="compass" href={exploreUrl(c.uid)}>
                            Explore
                          </LinkButton>
                        </Stack>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </>
        )
      )}
      <NewConnectionModal
        isOpen={creating}
        manifests={names}
        onDismiss={() => setCreating(false)}
        onCreate={async (name, manifest) => {
          const uid = await createConnection(name, manifest);
          locationService.push(connectionSettingsUrl(uid));
        }}
      />
    </PluginPage>
  );
}

export default ConnectionsPage;
