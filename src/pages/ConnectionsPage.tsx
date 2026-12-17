import React, { useState } from 'react';
import { PluginPage } from '@grafana/runtime';
import { Alert, Badge, Button, Card, EmptyState, LoadingPlaceholder } from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { parseRef } from '../shared/manifest';
import { connectionSettingsUrl, latest, pinConnection } from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';

/** Every connection (datasource) and the manifest version it is pinned to. */
function ConnectionsPage() {
  const { registry, connections, error, loading, reload } = useRegistry();
  const [busy, setBusy] = useState(false);

  const upgrade = async (uid: string, name: string) => {
    const head = latest(registry?.manifests[name]);
    if (!head) {
      return;
    }
    setBusy(true);
    try {
      await pinConnection(uid, head);
      await reload();
    } finally {
      setBusy(false);
    }
  };

  return (
    <PluginPage>
      <p>
        Connections are datasources. Each keeps its own URL, credentials and permissions, and is pinned to one manifest
        version.
      </p>
      {error && <Alert title="Could not load connections">{error}</Alert>}
      {loading && !registry && <LoadingPlaceholder text="Loading connections" />}
      {registry && connections.length === 0 && (
        <EmptyState variant="call-to-action" message="No connections yet">
          Open a manifest and choose Create connection.
        </EmptyState>
      )}
      {connections.map((c) => {
        const ref = parseRef(c.manifestRef);
        const head = ref && latest(registry?.manifests[ref.name]);
        const status = !ref || !head ? 'missing' : ref.version < head.version ? 'outdated' : 'latest';
        return (
          <Card key={c.uid} href={connectionSettingsUrl(c.uid)}>
            <Card.Heading>{c.name}</Card.Heading>
            <Card.Meta>{[c.manifestRef ?? 'no manifest', c.url || 'no URL set']}</Card.Meta>
            <Card.Tags>
              {status === 'latest' && <Badge color="green" text="Latest version" />}
              {status === 'outdated' && <Badge color="orange" text={`v${head!.version} available`} />}
              {status === 'missing' && <Badge color="red" text="Manifest not in registry" />}
            </Card.Tags>
            <Card.Actions>
              {status === 'outdated' && (
                <Button size="sm" disabled={busy} onClick={() => upgrade(c.uid, ref!.name)}>
                  Upgrade to v{head!.version}
                </Button>
              )}
              {ref && head && (
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => (window.location.href = prefixRoute(`${ROUTES.Manifests}/${ref.name}`))}
                >
                  Open manifest
                </Button>
              )}
            </Card.Actions>
          </Card>
        );
      })}
    </PluginPage>
  );
}

export default ConnectionsPage;
