import type { Monaco, MonacoEditor } from '@grafana/ui';
import { MANIFEST_SCHEMA, MANIFEST_SCHEMA_ID } from '../../shared/manifestSchema';

type JSONDefaults = Monaco['languages']['json']['jsonDefaults'];
type SchemaEntry = NonNullable<JSONDefaults['diagnosticsOptions']['schemas']>[number];

/** Replaces the manifest schema's file associations, keeping every other schema Grafana registered. */
function setManifestModels(json: JSONDefaults, models: string[]) {
  const options = json.diagnosticsOptions;
  const others = (options.schemas ?? []).filter((s) => s.uri !== MANIFEST_SCHEMA_ID);
  const ours: SchemaEntry[] =
    models.length > 0 ? [{ uri: MANIFEST_SCHEMA_ID, fileMatch: models, schema: MANIFEST_SCHEMA }] : [];
  json.setDiagnosticsOptions({ ...options, validate: true, schemas: [...others, ...ours] });
}

function manifestModels(json: JSONDefaults): string[] {
  const entry = json.diagnosticsOptions.schemas?.find((s) => s.uri === MANIFEST_SCHEMA_ID);
  return [...(entry?.fileMatch ?? [])];
}

/**
 * Applies the manifest JSON Schema to this editor's model only (MAN-FR-10, UI-FR-04): property and value
 * autocomplete with descriptions, and inline errors at their location. Other JSON editors in Grafana are not
 * affected. Returns the cleanup to call when the editor unmounts.
 */
export function attachManifestSchema(editor: MonacoEditor, monaco: Monaco): () => void {
  const model = editor.getModel()?.uri.toString();
  const json = monaco.languages.json?.jsonDefaults;
  if (!model || !json) {
    return () => {};
  }
  setManifestModels(json, [...manifestModels(json).filter((m) => m !== model), model]);
  return () =>
    setManifestModels(
      json,
      manifestModels(json).filter((m) => m !== model)
    );
}
