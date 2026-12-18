import React, { useState } from 'react';
import { useParams } from 'react-router-dom';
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
} from '@grafana/ui';
import { prefixRoute, ROUTES } from '../constants';
import { BLANK_MANIFEST, compareManifests, Manifest, parseManifest } from '../shared/manifest';
import {
  connectionSettingsUrl,
  createConnection,
  deleteManifest,
  discardDraft,
  publish,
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
  const [message, setMessage] = useState<{ severity: 'success' | 'error' | 'info'; text: string }>();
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
      setMessage({ severity: 'error', text: String((e as { data?: { message?: string } }).data?.message ?? e) });
      return false;
    } finally {
      setBusy(false);
    }
  };

  const user = config.bootData.user.login;
  const newConnection = canCreateConnections ? () => setCreatingConnection(true) : undefined;
  const onSaveDraft = () =>
    run(async () => {
      await saveDraft(name, draft!, user);
      if (isNew) {
        guard.navigate(prefixRoute(`${ROUTES.Manifests}/${name}`), true);
      }
    }, 'Draft saved. Connections keep using the published manifest until you publish.');
  const doPublish = () =>
    run(
      async () => {
        await publish(name, draft!, user);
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
                onClick={() => run(() => discardDraft(name), 'Draft discarded.')}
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
        {message && <Alert severity={message.severity} title={message.text} onRemove={() => setMessage(undefined)} />}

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
              onDelete={canEditManifests && used.length === 0 ? () => setConfirmDelete(true) : undefined}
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
        body="This removes the manifest and its history. No connections use it."
        confirmText="Delete"
        onConfirm={async () => {
          setConfirmDelete(false);
          await deleteManifest(name);
          guard.navigate(prefixRoute(ROUTES.Manifests));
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
          if (await run(() => saveDraft(name, draft!, user), 'Draft saved.')) {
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

export default ManifestPage;
