import React, { useState } from 'react';
import { useParams } from 'react-router-dom';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { config, locationService, PluginPage } from '@grafana/runtime';
import {
  Alert,
  Button,
  ConfirmModal,
  Field,
  Input,
  LoadingPlaceholder,
  Stack,
  Tab,
  TabContent,
  TabsBar,
  useStyles2,
} from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { BLANK_MANIFEST, compareManifests, Manifest, parseManifest } from '../shared/manifest';
import {
  Connection,
  connectionSettingsUrl,
  createConnection,
  deleteManifest,
  discardDraft,
  ExpectedEtag,
  publish,
  RegistryConflictError,
  saveDraft,
} from '../shared/registry';
import { useRegistry } from '../shared/useRegistry';
import { useUnsavedChangesGuard } from '../shared/useUnsavedChangesGuard';
import { READ_ONLY_MESSAGE, READ_ONLY_TITLE, usePermissions } from '../shared/permissions';
import { NewConnectionModal, StatusBadges, timeAgo, usePageStyles } from '../components/shared';
import { DefinitionTab } from './manifest/DefinitionTab';
import { PreviewTab } from './manifest/PreviewTab';
import { TestTab } from './manifest/TestTab';
import { ConnectionsTab } from './manifest/ConnectionsTab';
import { HistoryTab } from './manifest/HistoryTab';

const NAME_PATTERN = /^[a-z0-9][a-z0-9-]*$/;
type TabId = 'definition' | 'preview' | 'test' | 'connections' | 'history';

/** The editor shows the manifest body; the name is a separate field. */
export const bodyText = ({ name: _name, ...body }: Partial<Manifest>) => JSON.stringify(body, null, 2);

interface UnsavedInput {
  isNew: boolean;
  newName: string;
  text?: string;
  editing: boolean;
  saved?: Manifest;
}

/** Whether leaving the editor would lose work (UI-FR-10). */
export function hasUnsavedChanges({ isNew, newName, text, editing, saved }: UnsavedInput): boolean {
  if (editing) {
    return true;
  }
  if (isNew) {
    return newName.trim() !== '' || (text !== undefined && text !== bodyText(BLANK_MANIFEST));
  }
  return text !== undefined && text !== bodyText(saved ?? {});
}

interface Message {
  severity: 'success' | 'error' | 'info';
  text: string;
  /** Set when a write lost to another writer; offers to load the latest version (REG-FR-07). */
  conflict?: boolean;
}

const errorText = (e: unknown) => String((e as { data?: { message?: string } }).data?.message ?? e);

/** The message for a failed registry write. */
export function failureMessage(e: unknown): Message {
  if (e instanceof RegistryConflictError) {
    return {
      severity: 'error',
      conflict: e.exists,
      text: e.exists
        ? `${e.message} Load the latest version to see their change; your edits stay in the editor.`
        : e.message,
    };
  }
  return { severity: 'error', text: errorText(e) };
}

/** Create or edit one manifest: draft, test, publish, and see who uses it. */
function ManifestPage() {
  const s = usePageStyles();
  const { name: routeName = 'new' } = useParams();
  const isNew = routeName === 'new';
  const { registry, connections, loading, reload } = useRegistry();
  const entry = isNew ? undefined : registry?.manifests[routeName];
  const { canEditManifests, canCreateConnections } = usePermissions();

  const [text, setText] = useState<string>();
  // True while the code editor holds typed text it has not yet reported (it reports on blur).
  const [editing, setEditing] = useState(false);
  const [newName, setNewName] = useState('');
  const [tab, setTab] = useState<TabId>('definition');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>();
  const [confirmPublish, setConfirmPublish] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [creatingConnection, setCreatingConnection] = useState(false);

  const savedManifest = entry?.draft?.manifest ?? entry?.current?.manifest;
  const unsaved = canEditManifests && hasUnsavedChanges({ isNew, newName, text, editing, saved: savedManifest });
  const guard = useUnsavedChangesGuard(unsaved);

  if (loading && !registry) {
    return <LoadingPlaceholder text="Loading manifest" />;
  }
  if (isNew && !canEditManifests) {
    return (
      <PluginPage pageNav={{ text: 'New manifest' }}>
        <Alert severity="info" title={READ_ONLY_TITLE}>
          {READ_ONLY_MESSAGE}
        </Alert>
      </PluginPage>
    );
  }
  if (!isNew && registry && !entry) {
    return (
      <PluginPage>
        <Alert title={`Manifest "${routeName}" not found`} />
      </PluginPage>
    );
  }

  const name = isNew ? newName.trim() : routeName;
  const nameError = !name
    ? 'Give the manifest a name.'
    : !NAME_PATTERN.test(name)
      ? 'Use lowercase letters, digits and dashes.'
      : isNew && registry?.manifests[name]
        ? `A manifest called "${name}" already exists.`
        : undefined;

  // Until edited, the editor shows the draft, else the published manifest, else a blank one.
  const saved = savedManifest;
  const editorText = text ?? (saved ? bodyText(saved) : bodyText(BLANK_MANIFEST));
  let withName = editorText;
  try {
    withName = JSON.stringify({ ...JSON.parse(editorText), name });
  } catch {
    // parseManifest reports the JSON error
  }
  const { manifest: draft, error: draftError } = parseManifest(withName);
  const dirty = !saved || editorText !== bodyText(saved);
  const diff = draft ? compareManifests(entry?.current?.manifest, draft) : undefined;
  const unchangedFromPublished = !!entry?.current && editorText === bodyText(entry.current.manifest);
  const used = connections.filter((c) => c.manifest === routeName);
  const invalid = !!draftError || !!nameError;
  // The entry tag this page read; writes are refused if someone else changed the entry since.
  const expected: ExpectedEtag = isNew ? null : (entry?.etag ?? null);

  const run = async (fn: () => Promise<unknown>, success: string): Promise<boolean> => {
    setBusy(true);
    try {
      await fn();
      setMessage({ severity: 'success', text: success });
      setText(undefined);
      setEditing(false);
      await reload();
      return true;
    } catch (e) {
      setMessage(failureMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const user = config.bootData.user.login;
  const newConnection = canCreateConnections ? () => setCreatingConnection(true) : undefined;
  const onSaveDraft = () =>
    run(async () => {
      await saveDraft(name, draft!, expected, user);
      if (isNew) {
        guard.navigate(prefixRoute(`${ROUTES.Manifests}/${name}`), true);
      }
    }, 'Draft saved. Connections keep using the published manifest until you publish.');
  const doPublish = () =>
    run(
      async () => {
        await publish(name, draft!, expected, user);
        if (isNew) {
          guard.navigate(prefixRoute(`${ROUTES.Manifests}/${name}`), true);
        }
      },
      `Published. ${used.length} connection${used.length === 1 ? '' : 's'} now use this definition.`
    );

  return (
    <PluginPage
      pageNav={{ text: isNew ? 'New manifest' : name, subTitle: isNew ? undefined : saved?.description }}
      actions={
        canEditManifests && (
          <Stack gap={1}>
            {!isNew && entry?.draft && (
              <Button
                variant="secondary"
                fill="outline"
                icon="history"
                disabled={busy}
                onClick={() => run(() => discardDraft(name, expected), 'Draft discarded.')}
              >
                Discard draft
              </Button>
            )}
            <Button
              variant="secondary"
              icon="save"
              disabled={busy || invalid || (!dirty && !isNew)}
              onClick={onSaveDraft}
            >
              Save draft
            </Button>
            <Button
              icon="upload"
              disabled={busy || invalid || unchangedFromPublished}
              onClick={() => (diff?.breaking.length ? setConfirmPublish(true) : doPublish())}
            >
              Publish
            </Button>
          </Stack>
        )
      }
    >
      <Stack direction="column" gap={2}>
        {isNew ? (
          <Field
            label="Name"
            description="Connections refer to the manifest by this name. It cannot be changed later."
            invalid={!!newName && !!nameError}
            error={newName ? nameError : undefined}
            noMargin
          >
            <Input
              width={40}
              value={newName}
              placeholder="my-api"
              onChange={(e) => setNewName(e.currentTarget.value)}
            />
          </Field>
        ) : (
          <Stack gap={1} alignItems="center" wrap="wrap">
            <StatusBadges entry={entry} />
            <span className={s.muted}>
              {entry?.current &&
                `Published ${timeAgo(entry.current.publishedAt)}${entry.current.publishedBy ? ` by ${entry.current.publishedBy}` : ''}`}
              {entry?.draft && ` · Draft saved ${timeAgo(entry.draft.updatedAt)}`}
              {` · ${used.length} connection${used.length === 1 ? '' : 's'}`}
            </span>
          </Stack>
        )}

        {!canEditManifests && (
          <Alert severity="info" title={READ_ONLY_TITLE}>
            {READ_ONLY_MESSAGE}
          </Alert>
        )}
        {message && (
          <Alert severity={message.severity} title={message.text} onRemove={() => setMessage(undefined)}>
            {message.conflict && (
              <Button
                size="sm"
                variant="secondary"
                icon="sync"
                onClick={async () => {
                  setMessage(undefined);
                  await reload();
                }}
              >
                Load latest version
              </Button>
            )}
          </Alert>
        )}

        <TabsBar>
          <Tab
            label="Definition"
            icon="brackets-curly"
            active={tab === 'definition'}
            onChangeTab={() => setTab('definition')}
          />
          <Tab label="Preview" icon="eye" active={tab === 'preview'} onChangeTab={() => setTab('preview')} />
          {!isNew && <Tab label="Test" icon="play" active={tab === 'test'} onChangeTab={() => setTab('test')} />}
          {!isNew && (
            <Tab
              label="Connections"
              icon="plug"
              counter={used.length}
              active={tab === 'connections'}
              onChangeTab={() => setTab('connections')}
            />
          )}
          {!isNew && (
            <Tab
              label="History"
              icon="history"
              counter={(entry?.history.length ?? 0) + (entry?.current ? 1 : 0)}
              active={tab === 'history'}
              onChangeTab={() => setTab('history')}
            />
          )}
        </TabsBar>
        <TabContent>
          {tab === 'definition' && (
            <DefinitionTab
              text={editorText}
              onChange={(t) => {
                setText(t);
                setEditing(false);
              }}
              onEditing={setEditing}
              error={draftError}
              diff={diff}
              isNew={isNew}
              dirty={dirty}
              readOnly={!canEditManifests}
            />
          )}
          {tab === 'preview' && <PreviewTab manifest={draft} error={draftError} />}
          {tab === 'test' && entry && (
            <TestTab
              name={name}
              connections={used}
              draft={draft}
              hasSavedDraft={!!entry.draft}
              dirty={dirty}
              onSaveDraft={canEditManifests ? onSaveDraft : undefined}
              onNewConnection={newConnection}
            />
          )}
          {tab === 'connections' && entry && (
            <ConnectionsTab manifest={entry.current?.manifest} connections={used} onNew={newConnection} />
          )}
          {tab === 'history' && entry && (
            <HistoryTab
              entry={entry}
              onRestore={
                canEditManifests
                  ? (m) => {
                      setText(bodyText(m));
                      setEditing(false);
                      setTab('definition');
                      setMessage({
                        severity: 'info',
                        text: 'Loaded into the editor. Save as draft or publish to use it.',
                      });
                    }
                  : undefined
              }
              onDelete={canEditManifests ? () => setConfirmDelete(true) : undefined}
            />
          )}
        </TabContent>
      </Stack>

      <ConfirmModal
        isOpen={confirmPublish}
        title="Publish breaking changes?"
        body={
          <>
            <p>
              Every connection follows the published manifest. These changes can break saved panels, alerts or
              connection settings:
            </p>
            <ul>
              {diff?.breaking.map((b) => (
                <li key={b}>{b}</li>
              ))}
            </ul>
          </>
        }
        confirmText="Publish anyway"
        onConfirm={() => {
          setConfirmPublish(false);
          doPublish();
        }}
        onDismiss={() => setConfirmPublish(false)}
      />
      <ConfirmModal
        isOpen={confirmDelete}
        title={`Delete ${name}?`}
        body={<DeleteBody connections={used} />}
        confirmText={used.length > 0 ? 'Delete anyway' : 'Delete'}
        confirmationText={used.length > 0 ? name : undefined}
        onConfirm={async () => {
          setConfirmDelete(false);
          try {
            await deleteManifest(name, expected, { force: used.length > 0 });
            guard.navigate(prefixRoute(ROUTES.Manifests), true);
          } catch (e) {
            setMessage(failureMessage(e));
            await reload();
          }
        }}
        onDismiss={() => setConfirmDelete(false)}
      />
      <ConfirmModal
        isOpen={!!guard.pending}
        title="Unsaved changes"
        body="This manifest has changes that are not saved. Leave without saving them?"
        confirmText="Discard changes"
        dismissText="Keep editing"
        alternativeText={invalid ? undefined : 'Save draft and leave'}
        onConfirm={guard.leave}
        onAlternative={async () => {
          if (await run(() => saveDraft(name, draft!, expected, user), 'Draft saved.')) {
            guard.leave();
          } else {
            guard.stay();
          }
        }}
        onDismiss={guard.stay}
      />
      <NewConnectionModal
        isOpen={creatingConnection}
        manifests={[name]}
        defaultManifest={name}
        onDismiss={() => setCreatingConnection(false)}
        onCreate={async (connName) => {
          const uid = await createConnection(connName, name);
          locationService.push(connectionSettingsUrl(uid));
        }}
      />
    </PluginPage>
  );
}

const getDeleteStyles = (theme: GrafanaTheme2) => ({
  list: css({ paddingLeft: theme.spacing(3), margin: theme.spacing(1, 0, 2) }),
});

/** What deleting removes and, when connections use the manifest, which ones break (REG-FR-06). */
export function DeleteBody({ connections }: { connections: Connection[] }) {
  const s = useStyles2(getDeleteStyles);
  if (connections.length === 0) {
    return <p>This removes the manifest and its history. No connections use it.</p>;
  }
  return (
    <>
      <p>
        This removes the manifest and its history. These connections use it and will fail every query until a manifest
        with this name is published again:
      </p>
      <ul className={s.list} data-testid="delete-manifest-connections">
        {connections.map((c) => (
          <li key={c.uid}>{c.name}</li>
        ))}
      </ul>
      <p>Type the manifest name to confirm.</p>
    </>
  );
}

export default ManifestPage;
