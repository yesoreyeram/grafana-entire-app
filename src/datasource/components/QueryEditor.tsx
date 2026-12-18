import React, { useEffect, useState } from 'react';
import { Alert, InlineField, Input, LoadingPlaceholder, MultiSelect, Select, Stack } from '@grafana/ui';
import { QueryEditorProps, SelectableValue } from '@grafana/data';
import { getTemplateSrv } from '@grafana/runtime';
import { DataSource } from '../datasource';
import { isEmptyValue, Manifest, ManifestInput } from '../../shared/manifest';
import { MyDataSourceOptions, MyQuery } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

/** The query builder is generated from the selected query's params in the manifest. */
export function QueryEditor({ datasource, query, onChange, onRunQuery }: Props) {
  const [manifest, setManifest] = useState<Manifest>();
  const [error, setError] = useState<string>();

  // The manifest comes from the registry (via the backend), not from the connection's settings.
  useEffect(() => {
    let cancelled = false;
    datasource
      .loadManifest()
      .then((m) => !cancelled && setManifest(m))
      .catch((e) => !cancelled && setError(e?.data?.message ?? String(e)));
    return () => {
      cancelled = true;
    };
  }, [datasource]);

  if (error) {
    return (
      <Alert severity="warning" title={`Could not load manifest ${datasource.manifestName ?? ''}`}>
        {error}
      </Alert>
    );
  }
  if (!manifest) {
    return <LoadingPlaceholder text="Loading manifest" />;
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
    // The backend refuses a query with an empty required param (MAN-FR-07); show it before running.
    const missing = !!p.required && isEmptyValue(value);
    const fieldProps = {
      label,
      tooltip: p.description,
      required: p.required,
      invalid: missing,
      error: missing ? `${label} is required` : undefined,
    };
    const options: Array<SelectableValue<string>> = [
      ...(p.options ?? []).map((o) => ({ label: o, value: o })),
      ...variables,
    ];

    if (p.type === 'multiselect') {
      const current = Array.isArray(value) ? value : value !== undefined ? [String(value)] : [];
      return (
        <InlineField key={p.key} {...fieldProps}>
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
        <InlineField key={p.key} {...fieldProps}>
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
      <InlineField key={p.key} {...fieldProps}>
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
          inputId={`entire-query-${query.refId}`}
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
