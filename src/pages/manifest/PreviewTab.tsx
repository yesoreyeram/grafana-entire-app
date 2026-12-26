import React, { useState } from 'react';
import {
  Alert,
  Combobox,
  Field,
  InlineField,
  Input,
  MultiCombobox,
  RadioButtonGroup,
  SecretInput,
  Stack,
} from '@grafana/ui';
import {
  AUTH_LABELS,
  AuthType,
  Manifest,
  ManifestInput,
  ManifestQuery,
  resolveBaseUrl,
  urlType,
} from '../../shared/manifest';
import { URL_TYPE_LABEL, usePageStyles } from '../../components/shared';

/** What a query runs, in one line: its statement for sql, its method and path for http. */
function querySummary(query: ManifestQuery): string {
  if (query.sql !== undefined) {
    return query.sql;
  }
  return `${query.request?.method ?? 'GET'} ${query.request?.path ?? ''}`;
}

/** Shows the connection settings form and the query builder this manifest generates. */
export function PreviewTab({ manifest, error }: { manifest?: Manifest; error?: string }) {
  const s = usePageStyles();
  const [queryId, setQueryId] = useState<string>();
  if (!manifest || error) {
    return (
      <Alert severity="warning" title="Fix the manifest to see a preview">
        {error}
      </Alert>
    );
  }
  const query = manifest.queries.find((q) => q.id === queryId) ?? manifest.queries[0];
  const auth: AuthType[] = Array.from(new Set<AuthType>(['none', ...(manifest.auth?.types ?? [])]));
  const t = urlType(manifest);

  // Inputs only show what the real forms look like, so they keep no state. Each has an id so its label
  // names it; connection fields and query params can share a key, hence the prefix.
  const input = (f: ManifestInput, id: string) => {
    const opts = (f.options ?? []).map((o) => ({ label: o, value: o }));
    switch (f.type) {
      case 'secret':
        return <SecretInput id={id} width={30} isConfigured={false} onReset={() => {}} placeholder={f.placeholder} />;
      case 'select':
        return (
          <Combobox
            id={id}
            width={30}
            options={opts}
            value={f.default !== undefined ? String(f.default) : null}
            onChange={() => {}}
          />
        );
      case 'multiselect':
        return <MultiCombobox id={id} width={30} options={opts} value={[]} onChange={() => {}} />;
      default:
        return (
          <Input
            id={id}
            width={30}
            placeholder={f.placeholder}
            defaultValue={f.default !== undefined ? String(f.default) : ''}
          />
        );
    }
  };

  return (
    <div className={s.split} style={{ gridTemplateColumns: '1fr 1fr' }}>
      <div className={s.panel}>
        <h4>Connection settings</h4>
        <p className={s.muted}>What admins fill in when they create a connection from this manifest.</p>
        <Field
          label="URL"
          description={`${URL_TYPE_LABEL[t]}${manifest.url?.description ? ` · ${manifest.url.description}` : ''}`}
        >
          {t === 'input' ? (
            <Input width={50} placeholder={manifest.url?.placeholder ?? 'https://api.example.com'} />
          ) : (
            <code className={s.mono}>{resolveBaseUrl(manifest, '', {})}</code>
          )}
        </Field>
        {(manifest.connection?.fields ?? []).map((f) => (
          <Field key={f.key} label={f.label ?? f.key} description={f.description}>
            {input(f, `preview-config-${f.key}`)}
          </Field>
        ))}
        <Field label="Authentication">
          <RadioButtonGroup
            options={auth.map((a) => ({ label: AUTH_LABELS[a] ?? a, value: a }))}
            value={auth[auth.length > 1 ? 1 : 0]}
          />
        </Field>
      </div>
      <div className={s.panel}>
        <h4>Query builder</h4>
        <p className={s.muted}>What people see in a panel or Explore after picking a connection.</p>
        <Stack direction="column" gap={1}>
          <InlineField label="Query" labelWidth={12}>
            <Combobox
              id="preview-query"
              width={36}
              options={manifest.queries.map((q) => ({ label: q.label ?? q.id, value: q.id }))}
              value={query.id}
              onChange={(o) => setQueryId(o.value)}
            />
          </InlineField>
          {(query.params ?? []).map((p) => (
            <InlineField key={p.key} label={p.label ?? p.key} labelWidth={12} tooltip={p.description}>
              {input(p, `preview-param-${p.key}`)}
            </InlineField>
          ))}
          {(query.params ?? []).length === 0 && <p className={s.muted}>This query has no parameters.</p>}
          <div className={s.muted}>
            <span className={s.mono}>{querySummary(query)}</span>
          </div>
        </Stack>
      </div>
    </div>
  );
}
