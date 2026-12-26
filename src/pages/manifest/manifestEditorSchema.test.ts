import type { Monaco, MonacoEditor } from '@grafana/ui';

import { MANIFEST_SCHEMA, MANIFEST_SCHEMA_ID } from '../../shared/manifestSchema';
import { attachManifestSchema } from './manifestEditorSchema';

type Options = { validate?: boolean; schemas?: Array<{ uri: string; fileMatch?: string[]; schema?: unknown }> };

function fakeMonaco(initial: Options) {
  const json = {
    diagnosticsOptions: initial,
    setDiagnosticsOptions: jest.fn((next: Options) => {
      json.diagnosticsOptions = next;
    }),
  };
  return { json, monaco: { languages: { json: { jsonDefaults: json } } } as unknown as Monaco };
}

const editorFor = (uri?: string) =>
  ({ getModel: () => (uri ? { uri: { toString: () => uri } } : null) }) as unknown as MonacoEditor;

const dashboardSchema = { uri: 'grafana://dashboard', fileMatch: ['dash'], schema: {} };

describe('attachManifestSchema', () => {
  it('applies the schema to this model only and keeps other schemas', () => {
    const { json, monaco } = fakeMonaco({ validate: false, schemas: [dashboardSchema] });
    attachManifestSchema(editorFor('inmemory://model/1'), monaco);
    expect(json.diagnosticsOptions).toEqual({
      validate: true,
      schemas: [
        dashboardSchema,
        { uri: MANIFEST_SCHEMA_ID, fileMatch: ['inmemory://model/1'], schema: MANIFEST_SCHEMA },
      ],
    });
  });

  it('tracks several editors and removes each one on cleanup', () => {
    const { json, monaco } = fakeMonaco({ schemas: [dashboardSchema] });
    const detachFirst = attachManifestSchema(editorFor('inmemory://model/1'), monaco);
    const detachSecond = attachManifestSchema(editorFor('inmemory://model/2'), monaco);
    const ours = () => json.diagnosticsOptions.schemas?.find((s) => s.uri === MANIFEST_SCHEMA_ID);
    expect(ours()?.fileMatch).toEqual(['inmemory://model/1', 'inmemory://model/2']);

    detachFirst();
    expect(ours()?.fileMatch).toEqual(['inmemory://model/2']);
    detachSecond();
    expect(ours()).toBeUndefined();
    expect(json.diagnosticsOptions.schemas).toEqual([dashboardSchema]);
  });

  it('does nothing without a model or JSON support', () => {
    const { json, monaco } = fakeMonaco({});
    attachManifestSchema(editorFor(undefined), monaco)();
    attachManifestSchema(editorFor('inmemory://model/1'), { languages: {} } as unknown as Monaco)();
    expect(json.setDiagnosticsOptions).not.toHaveBeenCalled();
  });
});
