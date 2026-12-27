import React from 'react';
import { Alert, CodeEditor, Collapse, Icon, Stack } from '@grafana/ui';
import { usePageStyles } from '../../components/shared';
import { attachManifestSchema } from './manifestEditorSchema';

interface Props {
  text: string;
  onChange: (text: string) => void;
  /** Called while typing, before the editor loses focus: true when the text differs from `text`. */
  onEditing?: (editing: boolean) => void;
  error?: string;
  diff?: { breaking: string[]; changes: string[] };
  isNew: boolean;
  dirty: boolean;
  /** Users who can't edit manifests see the definition without being able to change it. */
  readOnly?: boolean;
}

/** JSON editor with live validation and a summary of changes against the published manifest. */
export function DefinitionTab({ text, onChange, onEditing, error, diff, isNew, readOnly = false }: Props) {
  const s = usePageStyles();
  const [help, setHelp] = React.useState(false);
  const detachSchema = React.useRef<() => void>(undefined);
  React.useEffect(() => () => detachSchema.current?.(), []);
  return (
    <div className={s.split}>
      <CodeEditor
        language="json"
        height={560}
        value={text}
        showLineNumbers
        showMiniMap={false}
        readOnly={readOnly}
        onChange={(value) => onEditing?.(value !== text)}
        onBlur={onChange}
        onSave={onChange}
        onEditorDidMount={(editor, monaco) => {
          detachSchema.current = attachManifestSchema(editor, monaco);
        }}
        monacoOptions={{ tabSize: 2, scrollBeyondLastLine: false }}
      />
      <Stack direction="column" gap={2}>
        {error ? (
          <Alert severity="error" title="Fix the manifest">
            {error}
          </Alert>
        ) : (
          <Alert severity="success" title="Valid manifest" />
        )}

        {!error && diff && (
          <div className={s.panel}>
            <h4>{isNew ? 'New manifest' : 'Compared with published'}</h4>
            {diff.breaking.length > 0 && (
              <>
                <p>
                  <Icon name="exclamation-triangle" /> <strong>Breaking for existing connections</strong>
                </p>
                <ul>
                  {diff.breaking.map((b) => (
                    <li key={b}>{b}</li>
                  ))}
                </ul>
              </>
            )}
            {diff.changes.length > 0 && (
              <ul className={s.muted}>
                {diff.changes.map((c) => (
                  <li key={c}>{c}</li>
                ))}
              </ul>
            )}
            {diff.breaking.length === 0 && diff.changes.length === 0 && <p className={s.muted}>Same as published.</p>}
          </div>
        )}

        <Collapse label="Manifest cheat sheet" isOpen={help} onToggle={() => setHelp(!help)}>
          <div className={s.muted}>
            <p>
              The editor suggests properties and values from the manifest schema (Ctrl+Space) and underlines what
              doesn&apos;t match it.
            </p>
            <p>
              <code>schemaVersion</code>: 1. <code>kind</code>: <code>http</code> or <code>sql</code>. At most 256 KiB
              and 200 queries.
            </p>
            <p>
              <code>sql</code> manifests declare a <code>driver</code> (<code>postgres</code>, <code>mysql</code>,{' '}
              <code>mssql</code>, <code>clickhouse</code>) and give each query a <code>sql</code> statement instead of a{' '}
              <code>request</code>; <code>{'${param}'}</code> values are bound, never written into the SQL. They have no{' '}
              <code>url</code>, <code>auth</code> or <code>health</code>.
            </p>
            <p>
              <code>url.type</code>: <code>input</code> (each connection enters a URL), <code>static</code> (fixed{' '}
              <code>url.value</code>), or <code>template</code> (<code>url.value</code> with{' '}
              <code>{'${config.key}'}</code> parts).
            </p>
            <p>
              <code>connection.fields</code>: extra settings per connection. Types: string, number, select, secret. A
              secret lists where it may be sent in <code>placement</code>: <code>headers</code> and <code>query</code>{' '}
              (names), <code>body</code> (POST) or <code>sql</code>. It can never be used in the URL or path.
            </p>
            <p>
              <code>auth.types</code>: none, basic, bearer, apiKey (<code>auth.apiKey.in</code> header or query).
            </p>
            <p>
              <code>queries[].params</code>: query builder inputs (string, number, select, multiselect). Use them in{' '}
              <code>request.path</code>, <code>query</code>, <code>headers</code> or <code>body</code> as{' '}
              <code>{'${key}'}</code>. Built-ins: <code>{'${__from}'}</code>, <code>{'${__to}'}</code>,{' '}
              <code>{'${__from:ms}'}</code>.
            </p>
            <p>
              <code>queries[].frame</code>: <code>rows</code> (JSON path) and <code>fields</code> (name, path, type:
              string, number, time, boolean). Without fields, columns are inferred.
            </p>
          </div>
        </Collapse>
      </Stack>
    </div>
  );
}
