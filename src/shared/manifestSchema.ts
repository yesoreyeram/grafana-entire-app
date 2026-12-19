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
      return `${at(error)}: unknown property ${JSON.stringify(params.additionalProperty)}`;
    case 'required':
      return `${at(error)}: missing property ${JSON.stringify(params.missingProperty)}`;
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

/**
 * Wrong types and unknown properties are shape problems: the rules can't read a manifest that has them, so
 * parseManifest reports them first and every other violation after its rules (as leafIssues in
 * pkg/manifest/schema.go splits them).
 */
const SHAPE_KEYWORDS = new Set(['type', 'additionalProperties']);

/** The schema check of one decoded manifest: shape violations and every other one, each sorted and unique. */
export interface SchemaReport {
  shape: string[];
  other: string[];
}

const sortedUnique = (messages: string[]) => Array.from(new Set(messages)).sort();

export function checkSchema(value: unknown): SchemaReport {
  const validate = validator();
  if (validate(value)) {
    return { shape: [], other: [] };
  }
  const errors = validate.errors ?? [];
  return {
    shape: sortedUnique(errors.filter((e) => SHAPE_KEYWORDS.has(e.keyword)).map(schemaMessage)),
    other: sortedUnique(errors.filter((e) => !SHAPE_KEYWORDS.has(e.keyword)).map(schemaMessage)),
  };
}

/** Every schema violation of a decoded manifest, sorted and without duplicates. */
export function schemaErrors(value: unknown): string[] {
  const { shape, other } = checkSchema(value);
  return [...shape, ...other].sort();
}

/** Schema violations as one validation error, or undefined when there are none. */
export function schemaError(messages: string[]): string | undefined {
  return messages.length > 0 ? `manifest does not match the schema: ${messages.join('; ')}` : undefined;
}
