import React, { useState } from 'react';
import { css } from '@emotion/css';
import { dateTimeFormatTimeAgo, GrafanaTheme2 } from '@grafana/data';
import { Badge, Button, Combobox, Field, Input, Modal, useStyles2 } from '@grafana/ui';
import { Manifest, SQL_DRIVER_LABELS, urlType } from '../shared/manifest';
import { RegistryEntry } from '../shared/registry';

export const URL_TYPE_LABEL = { input: 'URL per connection', static: 'Fixed URL', template: 'URL template' } as const;

/** Published / draft state of a registry entry. */
export function StatusBadges({ entry }: { entry?: RegistryEntry }) {
  return (
    <>
      {entry?.current ? (
        <Badge color="green" icon="check" text={`Published · rev ${entry.current.revision}`} />
      ) : (
        <Badge color="orange" icon="exclamation-triangle" text="Not published" />
      )}
      {entry?.current && entry.draft && <Badge color="blue" icon="pen" text="Unpublished changes" />}
    </>
  );
}

/** Where a manifest's connections go: the database of a sql manifest, the URL mode of an http one. */
export function TargetBadge({ manifest }: { manifest?: Manifest }) {
  if (manifest?.kind === 'sql' && manifest.driver) {
    return <Badge color="blue" icon="database" text={SQL_DRIVER_LABELS[manifest.driver] ?? manifest.driver} />;
  }
  const t = urlType(manifest);
  return <Badge color="purple" icon="link" text={URL_TYPE_LABEL[t]} tooltip={manifest?.url?.value} />;
}

export const timeAgo = (iso?: string) => (iso ? dateTimeFormatTimeAgo(iso) : '');

export function NewConnectionModal({
  isOpen,
  manifests,
  defaultManifest,
  onDismiss,
  onCreate,
}: {
  isOpen: boolean;
  manifests: string[];
  defaultManifest?: string;
  onDismiss: () => void;
  onCreate: (name: string, manifest: string) => Promise<void>;
}) {
  const [manifest, setManifest] = useState(defaultManifest);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const chosen = manifest ?? defaultManifest;
  return (
    <Modal title="New connection" isOpen={isOpen} onDismiss={onDismiss}>
      <p>A connection is a datasource that follows a manifest, with its own URL, credentials and permissions.</p>
      <Field label="Manifest">
        <Combobox
          id="new-connection-manifest"
          options={manifests.map((m) => ({ label: m, value: m }))}
          value={chosen ?? null}
          onChange={(o) => setManifest(o.value)}
          placeholder="Choose a manifest"
        />
      </Field>
      <Field label="Connection name">
        <Input
          id="new-connection-name"
          value={name}
          placeholder={chosen ? `${chosen} (prod)` : 'My API (prod)'}
          onChange={(e) => setName(e.currentTarget.value)}
        />
      </Field>
      <Modal.ButtonRow>
        <Button variant="secondary" fill="outline" onClick={onDismiss}>
          Cancel
        </Button>
        <Button
          disabled={!chosen || busy}
          icon={busy ? 'spinner' : 'plus'}
          onClick={async () => {
            setBusy(true);
            try {
              await onCreate(name || `${chosen} connection`, chosen!);
            } finally {
              setBusy(false);
            }
          }}
        >
          Create and configure
        </Button>
      </Modal.ButtonRow>
    </Modal>
  );
}

export const getPageStyles = (theme: GrafanaTheme2) => ({
  intro: css({ color: theme.colors.text.secondary, maxWidth: 880, marginBottom: theme.spacing(2) }),
  toolbar: css({
    display: 'flex',
    gap: theme.spacing(1),
    alignItems: 'center',
    marginBottom: theme.spacing(2),
    flexWrap: 'wrap',
  }),
  grid: css({ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(340px, 1fr))', gap: theme.spacing(2) }),
  tile: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1.5),
    padding: theme.spacing(2),
    background: theme.colors.background.secondary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    cursor: 'pointer',
    color: 'inherit',
    textAlign: 'left',
    '&:hover': { borderColor: theme.colors.border.strong, boxShadow: theme.shadows.z2 },
  }),
  tileTitle: css({ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: theme.spacing(1) }),
  tileName: css({ fontSize: theme.typography.h4.fontSize, fontWeight: theme.typography.fontWeightMedium, margin: 0 }),
  muted: css({ color: theme.colors.text.secondary, fontSize: theme.typography.bodySmall.fontSize }),
  description: css({ color: theme.colors.text.secondary, margin: 0, minHeight: 40 }),
  row: css({ display: 'flex', gap: theme.spacing(0.75), flexWrap: 'wrap', alignItems: 'center' }),
  stats: css({
    display: 'flex',
    gap: theme.spacing(3),
    borderTop: `1px solid ${theme.colors.border.weak}`,
    paddingTop: theme.spacing(1.5),
    marginTop: 'auto',
  }),
  statValue: css({ fontSize: theme.typography.h3.fontSize, lineHeight: 1 }),
  table: css({
    width: '100%',
    borderCollapse: 'collapse',
    'th, td': {
      padding: theme.spacing(1, 1.5),
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      textAlign: 'left',
      verticalAlign: 'middle',
    },
    th: {
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightMedium,
      fontSize: theme.typography.bodySmall.fontSize,
    },
    'tbody tr:hover': { background: theme.colors.action.hover },
  }),
  mono: css({ fontFamily: theme.typography.fontFamilyMonospace, fontSize: theme.typography.bodySmall.fontSize }),
  // Short table labels (auth type) stay on one line at narrow widths (UI-NFR-02).
  nowrap: css({ whiteSpace: 'nowrap' }),
  panel: css({
    padding: theme.spacing(2),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    background: theme.colors.background.secondary,
  }),
  split: css({
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 2fr) minmax(280px, 1fr)',
    gap: theme.spacing(2),
    alignItems: 'start',
  }),
});

export const usePageStyles = () => useStyles2(getPageStyles);
