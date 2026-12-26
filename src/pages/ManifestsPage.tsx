import React, { useState } from 'react';
import { locationService, PluginPage } from '@grafana/runtime';
import { Alert, Button, EmptyState, Icon, Input, LinkButton, LoadingPlaceholder, Stack, TagList } from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { SAMPLE_MANIFESTS } from '../shared/manifest';
import { publish, RegistryConflictError } from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';
import { READ_ONLY_MESSAGE, READ_ONLY_TITLE, usePermissions } from '../shared/permissions';
import { StatusBadges, TargetBadge, timeAgo, usePageStyles } from '../components/shared';

/** All manifests in the registry, as a searchable grid. */
function ManifestsPage() {
  const s = usePageStyles();
  const { registry, connections, registryError, connectionsError, loading, reload } = useRegistry();
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState('');
  const { canEditManifests } = usePermissions();

  const missingSamples = SAMPLE_MANIFESTS.filter((m) => !registry?.manifests[m.name]);
  const entries = Object.values(registry?.manifests ?? {})
    .filter((e) => {
      const m = e.current?.manifest ?? e.draft?.manifest;
      return `${e.name} ${m?.description ?? ''}`.toLowerCase().includes(search.toLowerCase());
    })
    .sort((a, b) => a.name.localeCompare(b.name));

  const addSamples = async () => {
    setBusy(true);
    try {
      for (const m of missingSamples) {
        try {
          // null: only create; a sample someone else added meanwhile is left as they made it.
          await publish(m.name, m, null);
        } catch (e) {
          if (!(e instanceof RegistryConflictError)) {
            throw e;
          }
        }
      }
      await reload();
    } finally {
      setBusy(false);
    }
  };

  return (
    <PluginPage
      actions={
        canEditManifests && (
          <Stack gap={1}>
            {missingSamples.length > 0 && (
              <Button variant="secondary" icon="import" disabled={busy || loading} onClick={addSamples}>
                Add samples
              </Button>
            )}
            <LinkButton icon="plus" href={prefixRoute(`${ROUTES.Manifests}/new`)}>
              New manifest
            </LinkButton>
          </Stack>
        )
      }
    >
      <p className={s.intro}>
        A manifest describes one HTTP API once: where it lives, how to authenticate, and which queries it offers. Every
        connection created from it follows the published manifest, so an update reaches all of them.
      </p>
      {!canEditManifests && (
        <Alert severity="info" title={READ_ONLY_TITLE}>
          {READ_ONLY_MESSAGE}
        </Alert>
      )}
      {registryError && <Alert title="Could not load the registry">{registryError}</Alert>}
      {connectionsError && <Alert title="Could not load connections">{connectionsError}</Alert>}
      {loading && !registry && <LoadingPlaceholder text="Loading manifests" />}

      {registry && Object.keys(registry.manifests).length === 0 ? (
        canEditManifests ? (
          <EmptyState
            variant="call-to-action"
            message="No manifests yet"
            button={
              <LinkButton icon="plus" href={prefixRoute(`${ROUTES.Manifests}/new`)}>
                New manifest
              </LinkButton>
            }
          >
            Describe an API or a database, or add samples to explore: httpbin, JSONPlaceholder, a Grafana stack and one
            per SQL database.
          </EmptyState>
        ) : (
          <EmptyState variant="not-found" message="No manifests yet">
            An administrator publishes manifests here; connections are created from them.
          </EmptyState>
        )
      ) : (
        <>
          <div className={s.toolbar}>
            <Input
              width={40}
              prefix={<Icon name="search" />}
              placeholder="Search manifests"
              value={search}
              onChange={(e) => setSearch(e.currentTarget.value)}
            />
          </div>
          <div className={s.grid}>
            {entries.map((e) => {
              const m = e.current?.manifest ?? e.draft?.manifest;
              const used = connections.filter((c) => c.manifest === e.name).length;
              return (
                <button
                  key={e.name}
                  type="button"
                  className={s.tile}
                  onClick={() => locationService.push(prefixRoute(`${ROUTES.Manifests}/${e.name}`))}
                >
                  <div className={s.tileTitle}>
                    <h3 className={s.tileName}>{e.name}</h3>
                    <Icon name="angle-right" />
                  </div>
                  <p className={s.description}>{m?.description || 'No description'}</p>
                  <div className={s.row}>
                    <StatusBadges entry={e} />
                    <TargetBadge manifest={m} />
                  </div>
                  {/* A sql connection signs in with its database user; auth types belong to http manifests. */}
                  {m?.kind !== 'sql' && <TagList tags={m?.auth?.types ?? ['none']} />}
                  <div className={s.stats}>
                    <div>
                      <div className={s.statValue}>{m?.queries.length ?? 0}</div>
                      <div className={s.muted}>queries</div>
                    </div>
                    <div>
                      <div className={s.statValue}>{connectionsError ? '—' : used}</div>
                      <div className={s.muted}>connections</div>
                    </div>
                    <div className={s.muted} style={{ marginLeft: 'auto', alignSelf: 'flex-end' }}>
                      {e.current
                        ? `Published ${timeAgo(e.current.publishedAt)}${e.current.publishedBy ? ` by ${e.current.publishedBy}` : ''}`
                        : `Draft saved ${timeAgo(e.draft?.updatedAt)}`}
                    </div>
                  </div>
                </button>
              );
            })}
          </div>
        </>
      )}
    </PluginPage>
  );
}

export default ManifestsPage;
