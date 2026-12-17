import React, { useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { PluginPage, config, locationService } from '@grafana/runtime';
import {
  Alert,
  Button,
  Card,
  CodeEditor,
  Field,
  FieldSet,
  Input,
  LinkButton,
  LoadingPlaceholder,
  Stack,
} from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { AUTH_LABELS, BLANK_MANIFEST, formatRef, parseManifest, parseRef } from '../shared/manifest';
import { connectionSettingsUrl, createConnection, latest, pinConnection, publish } from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';

/** Edit a manifest, publish new versions, and manage the connections that use it. */
function ManifestPage() {
  const { name = 'new' } = useParams();
  const isNew = name === 'new';
  const navigate = useNavigate();
  const { registry, connections, loading, reload } = useRegistry();
  const entry = isNew ? undefined : registry?.manifests[name];
  const head = latest(entry);

  const [text, setText] = useState<string>();
  const [message, setMessage] = useState<{ severity: 'success' | 'error'; text: string }>();
  const [busy, setBusy] = useState(false);
  const [connectionName, setConnectionName] = useState('');

  // Until edited, the editor shows the latest published version (or a blank manifest).
  const initialText = isNew
    ? JSON.stringify(BLANK_MANIFEST, null, 2)
    : head
      ? JSON.stringify(head.manifest, null, 2)
      : undefined;
  const editorText = text ?? initialText;

  if (loading && !registry) {
    return <LoadingPlaceholder text="Loading manifest" />;
  }
  if (!isNew && registry && !entry) {
    return (
      <PluginPage>
        <Alert title={`Manifest "${name}" not found`} />
      </PluginPage>
    );
  }

  const { manifest: draft, error: draftError } = parseManifest(editorText);
  const changed = !!head && editorText !== JSON.stringify(head.manifest, null, 2);
  const nextVersion = (head?.version ?? 0) + 1;
  const used = connections.filter((c) => parseRef(c.manifestRef)?.name === name);

  const onPublish = async () => {
    if (!draft || draftError) {
      return;
    }
    if (!isNew && draft.name !== name) {
      setMessage({
        severity: 'error',
        text: `The manifest name must stay "${name}". To make a new manifest, use New manifest.`,
      });
      return;
    }
    if (isNew && registry?.manifests[draft.name]) {
      setMessage({ severity: 'error', text: `A manifest called "${draft.name}" already exists.` });
      return;
    }
    setBusy(true);
    try {
      const v = await publish(draft, config.bootData.user.login);
      setMessage({ severity: 'success', text: `Published ${formatRef(draft.name, v.version)}.` });
      if (isNew) {
        navigate(prefixRoute(`${ROUTES.Manifests}/${draft.name}`));
      }
      await reload();
    } catch (e) {
      setMessage({ severity: 'error', text: String((e as { data?: { message?: string } }).data?.message ?? e) });
    } finally {
      setBusy(false);
    }
  };

  const onCreateConnection = async () => {
    if (!head) {
      return;
    }
    setBusy(true);
    try {
      const uid = await createConnection(connectionName || `${name} connection`, head);
      locationService.push(connectionSettingsUrl(uid));
    } catch (e) {
      setMessage({ severity: 'error', text: String((e as { data?: { message?: string } }).data?.message ?? e) });
      setBusy(false);
    }
  };

  const onPin = async (uid: string) => {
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
    <PluginPage
      pageNav={{ text: isNew ? 'New manifest' : name }}
      actions={
        <LinkButton variant="secondary" icon="arrow-left" href={prefixRoute(ROUTES.Manifests)}>
          All manifests
        </LinkButton>
      }
    >
      {message && <Alert severity={message.severity} title={message.text} onRemove={() => setMessage(undefined)} />}

      <FieldSet label={isNew ? 'Manifest' : `Manifest (latest: v${head?.version})`}>
        <Stack direction="column" gap={1}>
          <CodeEditor
            language="json"
            height={420}
            value={editorText ?? ''}
            showLineNumbers
            showMiniMap={false}
            onBlur={setText}
            onSave={setText}
          />
          {draftError && <Alert severity="warning" title={draftError} />}
          {draft && !draftError && (
            <div>
              Auth: {(draft.auth?.types ?? ['none']).map((t) => AUTH_LABELS[t] ?? t).join(', ')} · Connection fields:{' '}
              {(draft.connection?.fields ?? []).map((f) => f.key).join(', ') || 'none'} · Queries:{' '}
              {draft.queries.map((q) => q.label ?? q.id).join(', ')}
            </div>
          )}
          <Stack gap={1}>
            <Button icon="upload" disabled={busy || !!draftError || (!isNew && !changed)} onClick={onPublish}>
              {isNew ? 'Publish v1' : `Publish as v${nextVersion}`}
            </Button>
            {!isNew && !changed && (
              <span>Edit the manifest to publish a new version. Published versions never change.</span>
            )}
          </Stack>
        </Stack>
      </FieldSet>

      {!isNew && entry && (
        <FieldSet label="Connections">
          <p>
            Each connection is a datasource with its own URL and credentials, pinned to one version of this manifest.
          </p>
          {used.map((c) => {
            const ref = parseRef(c.manifestRef);
            const outdated = ref && head && ref.version < head.version;
            return (
              <Card key={c.uid} href={connectionSettingsUrl(c.uid)}>
                <Card.Heading>{c.name}</Card.Heading>
                <Card.Meta>{[c.manifestRef ?? 'no manifest', c.url || 'no URL set']}</Card.Meta>
                <Card.Actions>
                  {outdated && (
                    <Button size="sm" disabled={busy} onClick={() => onPin(c.uid)}>
                      Upgrade to v{head!.version}
                    </Button>
                  )}
                </Card.Actions>
              </Card>
            );
          })}
          <Stack gap={1} alignItems="flex-end">
            <Field label="New connection name" noMargin>
              <Input
                width={40}
                placeholder={`${name} connection`}
                value={connectionName}
                onChange={(e) => setConnectionName(e.currentTarget.value)}
              />
            </Field>
            <Button icon="plus" variant="secondary" disabled={busy || !head} onClick={onCreateConnection}>
              Create connection from v{head?.version}
            </Button>
          </Stack>
        </FieldSet>
      )}

      {!isNew && entry && (
        <FieldSet label="Version history">
          {[...entry.versions].reverse().map((v) => (
            <Card key={v.version}>
              <Card.Heading>v{v.version}</Card.Heading>
              <Card.Meta>
                {[
                  `Published ${new Date(v.publishedAt).toLocaleString()}${v.publishedBy ? ` by ${v.publishedBy}` : ''}`,
                  `${used.filter((c) => parseRef(c.manifestRef)?.version === v.version).length} connections`,
                ]}
              </Card.Meta>
              <Card.Actions>
                <Button size="sm" variant="secondary" onClick={() => setText(JSON.stringify(v.manifest, null, 2))}>
                  Load into editor
                </Button>
              </Card.Actions>
            </Card>
          ))}
        </FieldSet>
      )}
    </PluginPage>
  );
}

export default ManifestPage;
