import React, { useEffect, useState } from 'react';
import { Alert, Combobox, InlineField, LoadingPlaceholder, Stack } from '@grafana/ui';
import { QueryEditorProps } from '@grafana/data';
import { getTemplateSrv } from '@grafana/runtime';
import { DataSource } from '../datasource';
import { Manifest } from '../../shared/manifest';
import { MyDataSourceOptions, MyQuery } from '../types';
import { ParamValue } from '../queryParams';
import { ParamField } from './ParamField';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

/** Loads the connection's live manifest from the registry (via the backend). */
function useManifest(datasource: DataSource) {
  const [manifest, setManifest] = useState<Manifest>();
  const [error, setError] = useState<string>();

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

  return { manifest, error };
}

/** The query builder is generated from the selected query's params in the manifest (UI-FR-09). */
export function QueryEditor({ datasource, query, onChange, onRunQuery }: Props) {
  const { manifest, error } = useManifest(datasource);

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
  // A live manifest can drop a query that saved panels still use.
  const removed = query.queryId !== undefined && query.queryId !== '' && !selected;
  const params = query.params ?? {};
  const variables = getTemplateSrv()
    .getVariables()
    .map((v) => `$${v.name}`);
  const queryInputId = `entire-query-${query.refId}`;

  const setParam = (key: string, value: ParamValue, run: boolean) => {
    onChange({ ...query, params: { ...params, [key]: value } });
    if (run) {
      onRunQuery();
    }
  };

  return (
    <Stack direction="column" gap={1}>
      <InlineField label="Query" labelWidth={12} htmlFor={queryInputId} invalid={removed}>
        <Combobox
          id={queryInputId}
          width={40}
          placeholder="Choose a query"
          options={manifest.queries.map((q) => ({ label: q.label ?? q.id, value: q.id }))}
          value={selected ? selected.id : null}
          onChange={(o) => {
            // Params belong to one query, so switching starts from that query's defaults.
            onChange({ ...query, queryId: o.value, params: {} });
            onRunQuery();
          }}
        />
      </InlineField>
      {removed && (
        <Alert severity="warning" title={`Query "${query.queryId}" is no longer in manifest ${manifest.name}`}>
          Choose another query. This panel returns no data until you do.
        </Alert>
      )}
      {selected && (selected.params ?? []).length > 0 && (
        <Stack wrap="wrap" gap={1}>
          {(selected.params ?? []).map((p) => (
            <ParamField
              key={p.key}
              param={p}
              params={params}
              variables={variables}
              refId={query.refId}
              onChange={setParam}
              onBlur={onRunQuery}
            />
          ))}
        </Stack>
      )}
    </Stack>
  );
}
