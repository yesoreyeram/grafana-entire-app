import React, { useState } from 'react';
import { PluginPage, config } from '@grafana/runtime';
import { Alert, Button, Card, EmptyState, LinkButton, LoadingPlaceholder, Stack, TagList } from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { SAMPLE_MANIFESTS } from '../shared/manifest';
import { deleteManifest, latest, publish } from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';

/** Lists every manifest in the registry. */
function ManifestsPage() {
  const { registry, connections, error, loading, reload } = useRegistry();
  const [busy, setBusy] = useState(false);

  const missingSamples = SAMPLE_MANIFESTS.filter((m) => !registry?.manifests[m.name]);

  const addSamples = async () => {
    setBusy(true);
    try {
      for (const m of missingSamples) {
        await publish(m, config.bootData.user.login);
      }
      await reload();
    } finally {
      setBusy(false);
    }
  };

  const remove = async (name: string) => {
    setBusy(true);
    try {
      await deleteManifest(name);
      await reload();
    } finally {
      setBusy(false);
    }
  };

  const entries = Object.values(registry?.manifests ?? {}).sort((a, b) => a.name.localeCompare(b.name));

  return (
    <PluginPage
      actions={
        <Stack gap={1}>
          {missingSamples.length > 0 && (
            <Button variant="secondary" icon="import" disabled={busy || loading} onClick={addSamples}>
              Add sample manifests
            </Button>
          )}
          <LinkButton icon="plus" href={prefixRoute(`${ROUTES.Manifests}/new`)}>
            New manifest
          </LinkButton>
        </Stack>
      }
    >
      <p>
        A manifest describes one HTTP API: its connection fields, auth types and queries. Publish it once, then create
        as many connections (datasources) from it as you need, each with its own URL and credentials.
      </p>
      {error && <Alert title="Could not load the registry">{error}</Alert>}
      {loading && !registry && <LoadingPlaceholder text="Loading manifests" />}
      {registry && entries.length === 0 && (
        <EmptyState variant="call-to-action" message="No manifests yet">
          Add the httpbin and JSONPlaceholder samples, or write your own.
        </EmptyState>
      )}
      {entries.map((entry) => {
        const head = latest(entry);
        const used = connections.filter((c) => c.manifestRef?.startsWith(`${entry.name}@`));
        return (
          <Card key={entry.name} href={prefixRoute(`${ROUTES.Manifests}/${entry.name}`)}>
            <Card.Heading>{entry.name}</Card.Heading>
            <Card.Description>{head?.manifest.description}</Card.Description>
            <Card.Meta>
              {[
                `Latest v${head?.version}`,
                `${entry.versions.length} version${entry.versions.length === 1 ? '' : 's'}`,
                `${used.length} connection${used.length === 1 ? '' : 's'}`,
                `${head?.manifest.queries.length ?? 0} queries`,
              ]}
            </Card.Meta>
            <Card.Tags>
              <TagList tags={head?.manifest.auth?.types ?? ['none']} />
            </Card.Tags>
            <Card.SecondaryActions>
              <Button
                variant="secondary"
                fill="text"
                icon="trash-alt"
                disabled={busy || used.length > 0}
                tooltip={used.length > 0 ? 'Remove its connections first' : 'Delete every version of this manifest'}
                onClick={() => remove(entry.name)}
              >
                Delete
              </Button>
            </Card.SecondaryActions>
          </Card>
        );
      })}
    </PluginPage>
  );
}

export default ManifestsPage;
