// The manifest JSON Schema (MAN-FR-10): one schema for the editor's autocomplete and inline errors and for
// both validators. pkg/manifest/schema.go embeds a copy and formats its errors the same way (MAN-NFR-02).
import Ajv, { ErrorObject, ValidateFunction } from 'ajv';
import schema from '../schemas/manifest.schema.json';

export const MANIFEST_SCHEMA = schema;
export const MANIFEST_SCHEMA_ID = schema.$id;

let compiled: ValidateFunction | undefined;

function validator(): ValidateFunction {
  if (!compiled) {
    compiled = new Ajv({ allErrors: true, allowUnionTypes: true, strict: true }).compile(schema);
  }
  return compiled;
}

/** A JSON pointer to the value an error is about; "/" is the manifest itself. */
const at = (error: ErrorObject) => error.instancePath || '/';

const toJSON = (values: unknown[]) => values.map((v) => JSON.stringify(v)).join(', ');

/** One message per error, worded like leafMessages in pkg/manifest/schema.go. */
export function schemaMessage(error: ErrorObject): string {
  const params = error.params as Record<string, unknown>;
  switch (error.keyword) {
    case 'additionalProperties':
      return `${at(error)}: unknown property "${params.additionalProperty}"`;
    case 'required':
      return `${at(error)}: missing property "${params.missingProperty}"`;
    case 'type': {
      const want = String(params.type).split(',').sort();
      return `${at(error)}: must be ${want.join(' or ')}`;
    }
    case 'enum':
      return `${at(error)}: must be one of ${toJSON(params.allowedValues as unknown[])}`;
    default:
      return `${at(error)}: is not valid (${error.keyword})`;
  }
}

/** Every schema violation of a decoded manifest, sorted and without duplicates. */
export function schemaErrors(value: unknown): string[] {
  const validate = validator();
  if (validate(value)) {
    return [];
  }
  return Array.from(new Set((validate.errors ?? []).map(schemaMessage))).sort();
}

/** The schema check as one validation error, or undefined when the manifest matches the schema. */
export function validateSchema(value: unknown): string | undefined {
  const errors = schemaErrors(value);
  return errors.length > 0 ? `manifest does not match the schema: ${errors.join('; ')}` : undefined;
}
