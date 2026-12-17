import React from 'react';
import { Alert, InlineField, Input, MultiSelect, Select, Stack } from '@grafana/ui';
import { QueryEditorProps, SelectableValue } from '@grafana/data';
import { getTemplateSrv } from '@grafana/runtime';
import { DataSource } from '../datasource';
import { ManifestInput } from '../../shared/manifest';
import { MyDataSourceOptions, MyQuery } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

/** The query builder is generated from the selected query's params in the manifest. */
export function QueryEditor({ datasource, query, onChange, onRunQuery }: Props) {
  const manifest = datasource.manifest;
  if (!manifest) {
    return (
      <Alert severity="warning" title="No manifest">
        {datasource.manifestError ?? 'Add a manifest in the datasource settings.'}
      </Alert>
    );
  }

  const selected = manifest.queries.find((q) => q.id === query.queryId);
  const params = query.params ?? {};
  // Dashboard variables are offered as options so they can be used in any param.
  const variables = getTemplateSrv()
    .getVariables()
    .map((v) => ({ label: `$${v.name}`, value: `$${v.name}` }));

  const setParam = (key: string, value: string | string[], run = true) => {
    onChange({ ...query, params: { ...params, [key]: value } });
    if (run) {
      onRunQuery();
    }
  };

  const renderParam = (p: ManifestInput) => {
    const label = p.label ?? p.key;
    const value = params[p.key] ?? p.default;
    const options: Array<SelectableValue<string>> = [
      ...(p.options ?? []).map((o) => ({ label: o, value: o })),
      ...variables,
    ];

    if (p.type === 'multiselect') {
      const current = Array.isArray(value) ? value : value !== undefined ? [String(value)] : [];
      return (
        <InlineField key={p.key} label={label} tooltip={p.description}>
          <MultiSelect
            width={40}
            options={options}
            value={current}
            allowCustomValue
            onChange={(vals) => setParam(p.key, vals.map((v) => v.value!).filter(Boolean))}
          />
        </InlineField>
      );
    }
    if (p.type === 'select') {
      return (
        <InlineField key={p.key} label={label} tooltip={p.description}>
          <Select
            width={24}
            options={options}
            value={value !== undefined ? String(value) : null}
            isClearable
            allowCustomValue
            onChange={(o) => setParam(p.key, o?.value ?? '')}
          />
        </InlineField>
      );
    }
    return (
      <InlineField key={p.key} label={label} tooltip={p.description}>
        <Input
          width={24}
          type={p.type === 'number' ? 'number' : 'text'}
          placeholder={p.placeholder}
          value={value !== undefined ? String(value) : ''}
          onChange={(e) => setParam(p.key, e.currentTarget.value, false)}
          onBlur={() => onRunQuery()}
        />
      </InlineField>
    );
  };

  return (
    <Stack direction="column" gap={1}>
      <InlineField label="Query" labelWidth={12}>
        <Select
          width={40}
          options={manifest.queries.map((q) => ({ label: q.label ?? q.id, value: q.id }))}
          value={query.queryId ?? null}
          onChange={(o) => {
            onChange({ ...query, queryId: o.value, params: {} });
            onRunQuery();
          }}
        />
      </InlineField>
      {selected && (selected.params ?? []).length > 0 && (
        <Stack wrap="wrap" gap={1}>
          {(selected.params ?? []).map(renderParam)}
        </Stack>
      )}
    </Stack>
  );
}
