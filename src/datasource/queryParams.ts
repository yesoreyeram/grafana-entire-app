import { isEmptyValue, ManifestInput } from '../shared/manifest';

/** A param value as stored in the query model. */
export type ParamValue = string | string[];

// Grafana's three variable syntaxes: $name, ${name[:format]} and [[name[:format]]].
const VARIABLE_REF = /\$[A-Za-z_]\w*|\$\{[^}]+\}|\[\[[^\]]+\]\]/;

/** Whether a value refers to a dashboard variable, which is only resolved when the query runs. */
export function isVariableRef(value: string): boolean {
  return VARIABLE_REF.test(value);
}

/** The value a param has in the editor: the query's own value, else the manifest default. */
export function effectiveValue(p: ManifestInput, params: Record<string, ParamValue>): ParamValue | undefined {
  const value = params[p.key];
  if (value !== undefined) {
    return value;
  }
  if (p.default === undefined) {
    return undefined;
  }
  return Array.isArray(p.default) ? p.default.map(String) : String(p.default);
}

function isNumber(value: string): boolean {
  return value.trim() !== '' && Number.isFinite(Number(value));
}

function asList(value: ParamValue | undefined): string[] {
  if (value === undefined) {
    return [];
  }
  return Array.isArray(value) ? value : [value];
}

/**
 * The editor's validation message for a param, or undefined when the value is fine. It mirrors the
 * backend's checks (MAN-FR-07, MAN-FR-19) so a user sees a problem before running the query;
 * dashboard variables pass because their value is only known at run time.
 */
export function paramError(p: ManifestInput, value: ParamValue | undefined): string | undefined {
  const label = p.label ?? p.key;
  if (isEmptyValue(value)) {
    return p.required ? `${label} is required` : undefined;
  }
  const values = asList(value).filter((v) => v !== '' && !isVariableRef(v));
  if (p.type === 'number' && values.some((v) => !isNumber(v))) {
    return `${label} must be a number or a dashboard variable`;
  }
  const declared = p.options ?? [];
  if ((p.type === 'select' || p.type === 'multiselect') && declared.length > 0) {
    const unknown = values.find((v) => !declared.includes(v));
    if (unknown !== undefined) {
      return `${label}: "${unknown}" is not one of the options`;
    }
  }
  return undefined;
}
