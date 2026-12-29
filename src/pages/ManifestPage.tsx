import React, { useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { locationService, PluginPage } from '@grafana/runtime';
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
import {
  BLANK_MANIFEST,
  compareManifests,
  Manifest,
  ManifestDiff,
  needsReview,
  parseManifest,
} from '../shared/manifest';
import {
  Connection,
  connectionSettingsUrl,
  createConnection,
  deleteManifest,
  discardDraft,
  ExpectedEtag,
  publish,
  Registry,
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
import { ReviewChanges } from './manifest/ReviewChanges';

/** The name rule for new manifests, as in pkg/registry/service.go (MAN-FR-01). */
const NAME_PATTERN = /^[a-z0-9][a-z0-9-]*$/;
const MAX_NAME_LENGTH = 63;
/** The route parameter of the create form, so no manifest can have this name (REG-FR-17). */
const NEW_ROUTE = 'new';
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

/** Why a manifest can't be saved under this name, if it can't. */
export function nameProblem(name: string, taken: boolean): string | undefined {
  if (!name) {
    return 'Give the manifest a name.';
  }
  if (!NAME_PATTERN.test(name)) {
    return 'Use lowercase letters, digits and dashes.';
  }
  if (name.length > MAX_NAME_LENGTH) {
    return `Use at most ${MAX_NAME_LENGTH} characters.`;
  }
  if (name === NEW_ROUTE) {
    return `"${NEW_ROUTE}" is reserved. Choose another name.`;
  }
  return taken ? `A manifest called "${name}" already exists.` : undefined;
}

/**
 * The page of the manifest in the route. Each manifest gets its own editor, so unsaved text can't
 * follow the user to another manifest and be saved there (UI-FR-17).
 */
function ManifestPage() {
  const { name = NEW_ROUTE } = useParams();
  // What the create form reports once its manifest is saved; the new manifest's editor shows it.
  const [created, setCreated] = useState<Message>();
  useEffect(() => () => setCreated(undefined), [name]);
  return <ManifestEditor key={name} routeName={name} initialMessage={created} onCreated={setCreated} />;
}

interface ManifestEditorProps {
  routeName: string;
  initialMessage?: Message;
  onCreated: (message: Message) => void;
}

/** Create or edit one manifest: draft, test, publish, and see who uses it. */
function ManifestEditor({ routeName, initialMessage, onCreated }: ManifestEditorProps) {
  const s = usePageStyles();
  const isNew = routeName === NEW_ROUTE;
  const { registry, registryError, connections, connectionsError, loading, reload, setRegistry } = useRegistry();
  const entry = isNew ? undefined : registry?.manifests[routeName];
  const { canEditManifests, canInspect, canCreateConnections } = usePermissions();

  const [text, setText] = useState<string>();
  // True while the code editor holds typed text it has not yet reported (it reports on blur).
  const [editing, setEditing] = useState(false);
  const [newName, setNewName] = useState('');
  const [tab, setTab] = useState<TabId>('definition');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message | undefined>(initialMessage);
  const [confirmPublish, setConfirmPublish] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [creatingConnection, setCreatingConnection] = useState(false);

  const savedManifest = entry?.draft?.manifest ?? entry?.current?.manifest;
  const unsaved = canEditManifests && hasUnsavedChanges({ isNew, newName, text, editing, saved: savedManifest });
  const guard = useUnsavedChangesGuard(unsaved);

  if (!registry && !registryError) {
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
  if (!registry) {
    // Without the registry there is nothing to edit or to check a new name against (UI-FR-17).
    return (
      <PluginPage pageNav={{ text: isNew ? 'New manifest' : routeName }}>
        <LoadError title="Could not load the manifest" error={registryError} busy={loading} onRetry={reload} />
      </PluginPage>
    );
  }
  if (!isNew && !entry) {
    return (
      <PluginPage>
        <Alert title={`Manifest "${routeName}" not found`} />
      </PluginPage>
    );
  }

  const name = isNew ? newName.trim() : routeName;
  const nameError = isNew ? nameProblem(name, !!registry.manifests[name]) : undefined;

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
  const diff = draft && !draftError ? compareManifests(entry?.current?.manifest, draft) : undefined;
  const unchangedFromPublished = !!entry?.current && editorText === bodyText(entry.current.manifest);
  const used = connections.filter((c) => c.manifest === routeName);
  const invalid = !!draftError || !!nameError;
  // The entry tag this page read; writes are refused if someone else changed the entry since.
  const expected: ExpectedEtag = isNew ? null : (entry?.etag ?? null);

  // Writes and then shows the registry the server returned. The editor is read-only meanwhile; text
  // set in another way, such as restoring a revision, is newer than what was written, so it stays.
  const run = async (write: () => Promise<Registry>, success: string): Promise<boolean> => {
    const written = text;
    setBusy(true);
    try {
      const next = await write();
      if (!isNew) {
        setRegistry(next);
      }
      setMessage({ severity: 'success', text: success });
      setText((current) => (current === written ? undefined : current));
      setEditing(false);
      return true;
    } catch (e) {
      setMessage(failureMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  // A new manifest moves on to its own page, which shows the outcome.
  const runAndOpen = async (write: () => Promise<Registry>, success: string) => {
    if ((await run(write, success)) && isNew) {
      onCreated({ severity: 'success', text: success });
      guard.navigate(prefixRoute(`${ROUTES.Manifests}/${name}`), true);
    }
  };

  const newConnection = canCreateConnections ? () => setCreatingConnection(true) : undefined;
  const onSaveDraft = () =>
    runAndOpen(
      () => saveDraft(name, draft!, expected),
      'Draft saved. Connections keep using the published manifest until you publish.'
    );
  const connectionCount = connectionsError ? undefined : `${used.length} connection${used.length === 1 ? '' : 's'}`;
  const doPublish = () =>
    runAndOpen(
      () => publish(name, draft!, expected),
      `Published. ${connectionCount ?? 'All its connections'} now use this definition.`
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
              onClick={() => (needsReview(diff) ? setConfirmPublish(true) : doPublish())}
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
              {connectionCount && ` · ${connectionCount}`}
            </span>
          </Stack>
        )}

        {!canEditManifests && (
          <Alert severity="info" title={READ_ONLY_TITLE}>
            {READ_ONLY_MESSAGE}
          </Alert>
        )}
        {registryError && (
          <LoadError
            title="Could not refresh the manifest. It may be out of date"
            error={registryError}
            busy={loading}
            onRetry={reload}
          />
        )}
        {connectionsError && (
          <LoadError
            title="Could not load the connections of this manifest"
            error={connectionsError}
            busy={loading}
            onRetry={reload}
          />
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
              counter={connectionsError ? undefined : used.length}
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
              readOnly={!canEditManifests || busy}
            />
          )}
          {tab === 'preview' && <PreviewTab manifest={draft} error={draftError} />}
          {tab === 'test' && entry && (
            <TestTab
              name={name}
              connections={used}
              draft={draft}
              hasSavedDraft={!!entry.draft}
              canTestDrafts={canEditManifests}
              canInspect={canInspect}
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
        title="Publish breaking or security-relevant changes?"
        body={diff && <PublishBody diff={diff} connections={connectionsError ? undefined : used.length} />}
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
        body={<DeleteBody connections={used} unknown={!!connectionsError} />}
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
          if (await run(() => saveDraft(name, draft!, expected), 'Draft saved.')) {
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

interface LoadErrorProps {
  title: string;
  error?: string;
  busy: boolean;
  onRetry: () => void;
}

/** A failed load, with a way to try again. */
function LoadError({ title, error, busy, onRetry }: LoadErrorProps) {
  return (
    <Alert severity="error" title={title}>
      <Stack direction="column" gap={1} alignItems="flex-start">
        {error}
        <Button size="sm" variant="secondary" icon="sync" disabled={busy} onClick={onRetry}>
          Try again
        </Button>
      </Stack>
    </Alert>
  );
}

/**
 * What to review before publishing, and how many connections it reaches (AUTH-UI-02). `connections` is undefined when
 * they could not be loaded.
 */
export function PublishBody({ diff, connections }: { diff: ManifestDiff; connections?: number }) {
  return (
    <>
      <p>
        {connections === undefined
          ? 'The connections could not be loaded, so it is not known how many use this manifest.'
          : `${connections} connection${connections === 1 ? ' uses' : 's use'} this manifest.`}{' '}
        Every connection follows the published manifest, so these changes apply as soon as you publish:
      </p>
      <ReviewChanges diff={diff} />
    </>
  );
}

const getDeleteStyles = (theme: GrafanaTheme2) => ({
  list: css({ paddingLeft: theme.spacing(3), margin: theme.spacing(1, 0, 2) }),
});

/** What deleting removes and, when connections use the manifest, which ones break (REG-FR-06). */
export function DeleteBody({ connections, unknown = false }: { connections: Connection[]; unknown?: boolean }) {
  const s = useStyles2(getDeleteStyles);
  if (unknown && connections.length === 0) {
    return (
      <p>
        This removes the manifest and its history. The connections could not be loaded; if any use it, nothing is
        deleted and they are listed.
      </p>
    );
  }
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
