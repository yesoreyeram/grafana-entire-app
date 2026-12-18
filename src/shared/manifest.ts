// Manifest types (mirror pkg/manifest/manifest.go) and helpers shared by the
// app (registry pages) and the nested datasource (connections).
import httpbin from '../samples/httpbin.manifest.json';
import jsonplaceholder from '../samples/jsonplaceholder.manifest.json';
import grafanaStack from '../samples/grafana-stack.manifest.json';
import { validateSchema } from './manifestSchema';

export type InputType = 'string' | 'number' | 'select' | 'multiselect' | 'secret';

export interface ManifestInput {
  key: string;
  label?: string;
  type?: InputType;
  options?: string[];
  default?: string | string[] | number;
  placeholder?: string;
  description?: string;
  /** A required input must have a value (or a default) before a query runs (MAN-FR-03, MAN-FR-07). */
  required?: boolean;
}

export interface ManifestRequest {
  method?: string;
  path: string;
  query?: Record<string, string>;
  headers?: Record<string, string>;
  body?: string;
}

export interface ManifestField {
  name: string;
  path: string;
  type?: string;
}

export interface ManifestQuery {
  id: string;
  label?: string;
  params?: ManifestInput[];
  request: ManifestRequest;
  frame?: { rows?: string; fields?: ManifestField[] };
}

export type AuthType = 'none' | 'basic' | 'bearer' | 'apiKey';

export const AUTH_LABELS: Record<AuthType, string> = {
  none: 'No auth',
  basic: 'Basic auth',
  bearer: 'Bearer token',
  apiKey: 'API key',
};

/**
 * Where a connection's base URL comes from:
 * - input (default): each connection enters its own URL
 * - static: always `value`; connections only differ in credentials (multi-tenant SaaS)
 * - template: `value` with ${config.key} parts that each connection fills in
 */
export type URLType = 'input' | 'static' | 'template';

export interface ManifestURL {
  type?: URLType;
  value?: string;
  placeholder?: string;
  description?: string;
}

/** The runtime a manifest runs on (MAN-FR-15). */
export type ManifestKind = 'http' | 'sql';

export interface Manifest {
  /** Format version (MAN-FR-16); manifests without one are migrated to SCHEMA_VERSION. */
  schemaVersion?: number;
  kind?: ManifestKind;
  name: string;
  description?: string;
  url?: ManifestURL;
  connection?: { fields?: ManifestInput[] };
  auth?: { types?: AuthType[]; apiKey?: { in?: 'header' | 'query'; name?: string } };
  health?: ManifestRequest;
  queries: ManifestQuery[];
}

export const urlType = (m?: Manifest): URLType => m?.url?.type ?? 'input';

/** The base URL a connection will call, for display. */
export function resolveBaseUrl(m: Manifest, instanceUrl: string | undefined, config: Record<string, string> = {}) {
  switch (urlType(m)) {
    case 'static':
      return m.url?.value ?? '';
    case 'template':
      return (m.url?.value ?? '').replace(/\$\{config\.([^}]+)\}/g, (_, key: string) => {
        const field = m.connection?.fields?.find((f) => f.key === key);
        return config[key] || (field?.default !== undefined ? String(field.default) : `{${key}}`);
      });
    default:
      return instanceUrl ?? '';
  }
}

const ALLOWED_METHODS = ['GET', 'POST'];

/** Headers a manifest can't set (SEC-FR-04); mirrors deniedHeaders in pkg/manifest/request_rules.go. */
const DENIED_HEADERS = new Set([
  'host',
  'cookie',
  'content-length',
  'connection',
  'keep-alive',
  'proxy-authenticate',
  'proxy-authorization',
  'proxy-connection',
  'te',
  'trailer',
  'transfer-encoding',
  'upgrade',
]);

function checkPath(path: string): string | undefined {
  if (path !== '' && !path.startsWith('/')) {
    return `path "${path}" must start with /`;
  }
  if (/[?#]/.test(path)) {
    return `path "${path}" can't contain ? or #: put query parameters in request.query`;
  }
  if (path.includes('\\')) {
    return `path "${path}" can't contain a backslash`;
  }
  if (path.split('/').some((seg) => seg === '.' || seg === '..')) {
    return `path "${path}" can't contain . or .. segments`;
  }
  return undefined;
}

function checkHeader(name: string): string | undefined {
  const lower = name.trim().toLowerCase();
  if (!lower) {
    return `header names can't be empty`;
  }
  if (DENIED_HEADERS.has(lower) || lower.startsWith('x-grafana-')) {
    return `header "${name}" can't be set by a manifest`;
  }
  return undefined;
}

/**
 * Checks one request template against the same rules as the backend (HTTP-FR-03, SEC-FR-04):
 * GET or POST only, a path that stays under the base URL, and no reserved headers.
 */
export function validateRequest(where: string, request: ManifestRequest | undefined): string | undefined {
  if (!request) {
    return undefined;
  }
  if (request.method && !ALLOWED_METHODS.includes(request.method.toUpperCase())) {
    return `${where}: method "${request.method}" is not allowed: queries can only use GET or POST`;
  }
  const pathError = checkPath(request.path ?? '');
  if (pathError) {
    return `${where}: ${pathError}`;
  }
  const headerError = Object.keys(request.headers ?? {})
    .sort()
    .map(checkHeader)
    .find(Boolean);
  return headerError ? `${where}: ${headerError}` : undefined;
}

const AUTH_TYPES: AuthType[] = ['none', 'basic', 'bearer', 'apiKey'];

/**
 * Checks auth.types and auth.apiKey with the same rules as validateAuth in pkg/manifest/auth_rules.go
 * (AUTH-FR-02): known auth types only, an API key in a header or the query, and no reserved header name.
 */
export function validateAuth(auth: Manifest['auth']): string | undefined {
  const unsupported = (auth?.types ?? []).find((t) => !AUTH_TYPES.includes(t));
  if (unsupported !== undefined) {
    return `auth.types: "${unsupported}" is not supported: use none, basic, bearer or apiKey`;
  }
  const where = auth?.apiKey?.in;
  const location = where?.toLowerCase() ?? '';
  if (location !== '' && location !== 'header' && location !== 'query') {
    return `auth.apiKey.in must be header or query, not "${where}"`;
  }
  const name = auth?.apiKey?.name;
  if (name && location !== 'query') {
    const headerError = checkHeader(name);
    return headerError ? `auth.apiKey.name: ${headerError}` : undefined;
  }
  return undefined;
}

const CONNECTION_FIELD_TYPES: InputType[] = ['string', 'number', 'select', 'secret'];
const QUERY_PARAM_TYPES: InputType[] = ['string', 'number', 'select', 'multiselect'];

/** A default as text: one value, or each value of a list (mirrors defaultValues in pkg/manifest/input_rules.go). */
function defaultValues(d: ManifestInput['default']): string[] {
  if (d === undefined || d === null) {
    return [];
  }
  return Array.isArray(d) ? d.map(String) : [String(d)];
}

function checkInput(input: ManifestInput, types: InputType[]): string | undefined {
  const t = input.type ?? 'string';
  if (!types.includes(t)) {
    return `type "${input.type}" is not supported: use ${types.join(', ')}`;
  }
  if (t === 'secret' && input.default !== undefined && input.default !== null) {
    return `a secret can't have a default`;
  }
  if ((t === 'select' || t === 'multiselect') && (input.options ?? []).length > 0) {
    const outside = defaultValues(input.default).find((d) => !input.options!.includes(d));
    if (outside !== undefined) {
      return `default "${outside}" is not one of the options`;
    }
  }
  return undefined;
}

function checkInputList(where: string, inputs: ManifestInput[] | undefined, types: InputType[]): string | undefined {
  const seen = new Set<string>();
  for (const input of inputs ?? []) {
    if (!input.key?.trim()) {
      return `${where}: every input needs a key`;
    }
    if (seen.has(input.key)) {
      return `${where}: key "${input.key}" is used twice`;
    }
    seen.add(input.key);
    const error = checkInput(input, types);
    if (error) {
      return `${where}: "${input.key}": ${error}`;
    }
  }
  return undefined;
}

/**
 * Checks connection fields and query params with the same rules as validateInputs in
 * pkg/manifest/input_rules.go (MAN-FR-03, MAN-FR-07).
 */
export function validateInputs(manifest: Manifest): string | undefined {
  return (
    checkInputList('connection.fields', manifest.connection?.fields, CONNECTION_FIELD_TYPES) ??
    manifest.queries.map((q) => checkInputList(`query "${q.id}" params`, q.params, QUERY_PARAM_TYPES)).find(Boolean)
  );
}

/** Matches a template reference such as ${param} or ${config.key}; mirrors Placeholder in pkg/manifest/reference_rules.go. */
const PLACEHOLDER = /\$\{([^}]+)\}/g;
const CONFIG_PREFIX = 'config.';
/** References every request template may use: the dashboard time range (MAN-FR-08). */
const BUILTIN_REFS = ['__from', '__to', '__from:ms', '__to:ms'];

/** The names a template references, in order of appearance. */
export function templateReferences(template: string | undefined): string[] {
  return Array.from((template ?? '').matchAll(PLACEHOLDER), (m) => m[1]);
}

/** What a template may reference: connection fields, plus a query's params and the time range for requests. */
interface ReferenceScope {
  fields: Set<string>;
  params?: Set<string>;
  builtins: boolean;
}

function declares(scope: ReferenceScope, ref: string): boolean {
  if (ref.startsWith(CONFIG_PREFIX)) {
    return scope.fields.has(ref.slice(CONFIG_PREFIX.length));
  }
  if (scope.builtins && BUILTIN_REFS.includes(ref)) {
    return true;
  }
  return scope.params?.has(ref) ?? false;
}

function referenceHint(scope: ReferenceScope): string {
  if (!scope.builtins) {
    return 'only ${config.<key>} of a declared connection field can be used here';
  }
  const rest = '${config.<key>} of a declared connection field, ${__from}, ${__to}, ${__from:ms} or ${__to:ms}';
  return scope.params ? `declare it as a param of this query, or use ${rest}` : `use ${rest}`;
}

function checkReferences(where: string, template: string | undefined, scope: ReferenceScope): string | undefined {
  const unknown = templateReferences(template).find((ref) => !declares(scope, ref));
  return unknown === undefined ? undefined : `${where}: unknown reference \${${unknown}}: ${referenceHint(scope)}`;
}

function checkMapReferences(
  where: string,
  values: Record<string, string> | undefined,
  scope: ReferenceScope
): string | undefined {
  return Object.keys(values ?? {})
    .sort()
    .map((key) => checkReferences(`${where}.${key}`, values![key], scope))
    .find(Boolean);
}

/** Checks the rendered parts of a request: path, query values, header values and body. */
function checkRequestReferences(
  where: string,
  request: ManifestRequest | undefined,
  scope: ReferenceScope
): string | undefined {
  if (!request) {
    return undefined;
  }
  return (
    checkReferences(`${where}.path`, request.path, scope) ??
    checkMapReferences(`${where}.query`, request.query, scope) ??
    checkMapReferences(`${where}.headers`, request.headers, scope) ??
    checkReferences(`${where}.body`, request.body, scope)
  );
}

function checkURLReferences(manifest: Manifest, fields: Set<string>): string | undefined {
  const value = manifest.url?.value;
  switch (urlType(manifest)) {
    case 'template':
      return checkReferences('url.value', value, { fields, builtins: false });
    case 'static': {
      const [first] = templateReferences(value);
      return first === undefined ? undefined : `url.value: \${${first}} is only filled in when url.type is template`;
    }
    default:
      return undefined;
  }
}

const keySet = (inputs: ManifestInput[] | undefined) => new Set((inputs ?? []).map((i) => i.key));

/**
 * Checks that templates reference only declared params, declared connection fields and the time range,
 * with the same rules as validateReferences in pkg/manifest/reference_rules.go (MAN-FR-12).
 */
export function validateReferences(manifest: Manifest): string | undefined {
  const fields = keySet(manifest.connection?.fields);
  return (
    checkURLReferences(manifest, fields) ??
    checkRequestReferences('health', manifest.health, { fields, builtins: true }) ??
    manifest.queries
      .map((q) =>
        checkRequestReferences(`query "${q.id}": request`, q.request, {
          fields,
          params: keySet(q.params),
          builtins: true,
        })
      )
      .find(Boolean)
  );
}

/** Whether a param or field value counts as empty for `required` (mirrors stringify in pkg/plugin/runtime.go). */
export function isEmptyValue(value: unknown): boolean {
  if (value === undefined || value === null) {
    return true;
  }
  if (Array.isArray(value)) {
    return value.every(isEmptyValue);
  }
  return String(value) === '';
}

/** Mirrors the constants in pkg/manifest/format_rules.go (MAN-FR-15, MAN-FR-16, MAN-NFR-01). */
export const SCHEMA_VERSION = 1;
export const MANIFEST_KINDS: ManifestKind[] = ['http', 'sql'];
export const MAX_MANIFEST_BYTES = 256 * 1024;
export const MAX_QUERIES = 200;

/** UTF-8 length of a string, which is what the backend's size limit counts. */
export function utf8Length(text: string): number {
  let bytes = 0;
  for (const ch of text) {
    const code = ch.codePointAt(0)!;
    bytes += code < 0x80 ? 1 : code < 0x800 ? 2 : code < 0x10000 ? 3 : 4;
  }
  return bytes;
}

/**
 * Checks schemaVersion, kind and the query count with the same rules as migrate and validateFormat in
 * pkg/manifest/format_rules.go. A manifest without a schemaVersion predates versioning and is an HTTP manifest.
 */
export function validateFormat(manifest: Manifest): string | undefined {
  const version: unknown = manifest.schemaVersion;
  if (version !== undefined) {
    if (typeof version !== 'number' || !Number.isInteger(version) || version < 1) {
      return `schemaVersion must be a whole number of at least 1, not ${JSON.stringify(version)}`;
    }
    if (version > SCHEMA_VERSION) {
      return `schemaVersion ${version} is newer than this plugin supports (${SCHEMA_VERSION}): upgrade the Entire plugin`;
    }
  }
  const kind: unknown = manifest.kind;
  if (kind === undefined) {
    if (version !== undefined) {
      return 'kind must be http or sql: every manifest with a schemaVersion declares its kind';
    }
  } else if (!MANIFEST_KINDS.includes(kind as ManifestKind)) {
    return `kind must be http or sql, not ${JSON.stringify(kind)}`;
  }
  const count = Array.isArray(manifest.queries) ? manifest.queries.length : 0;
  if (count > MAX_QUERIES) {
    return `a manifest can have at most ${MAX_QUERIES} queries, not ${count}`;
  }
  return undefined;
}

export function parseManifest(text?: string): { manifest?: Manifest; error?: string } {
  if (!text || !text.trim()) {
    return { error: 'The manifest is empty.' };
  }
  const size = utf8Length(text);
  if (size > MAX_MANIFEST_BYTES) {
    return { error: `The manifest is larger than ${MAX_MANIFEST_BYTES / 1024} KiB (${size} bytes).` };
  }
  try {
    const manifest = JSON.parse(text) as Manifest;
    const formatError = validateFormat(manifest);
    if (formatError) {
      return { manifest, error: formatError };
    }
    if (!Array.isArray(manifest.queries) || manifest.queries.length === 0) {
      return { manifest, error: 'Add at least one entry to "queries".' };
    }
    const t = urlType(manifest);
    if (!['input', 'static', 'template'].includes(t)) {
      return { manifest, error: 'url.type must be input, static or template.' };
    }
    if (t !== 'input' && !manifest.url?.value) {
      return { manifest, error: `url.value is required when url.type is "${t}".` };
    }
    const ids = manifest.queries.map((q) => q.id);
    if (ids.some((id) => !id)) {
      return { manifest, error: 'Every query needs an "id".' };
    }
    const dupe = ids.find((id, i) => ids.indexOf(id) !== i);
    if (dupe) {
      return { manifest, error: `Query id "${dupe}" is used twice.` };
    }
    const requestError =
      validateRequest('health', manifest.health) ??
      manifest.queries.map((q) => validateRequest(`query "${q.id}"`, q.request)).find(Boolean);
    // The schema runs last, as in pkg/manifest: the rules name problems in manifest terms (MAN-FR-10).
    const error =
      requestError ??
      validateAuth(manifest.auth) ??
      validateInputs(manifest) ??
      validateReferences(manifest) ??
      validateSchema(manifest);
    if (error) {
      return { manifest, error };
    }
    return { manifest };
  } catch (e) {
    return { error: `Not valid JSON: ${(e as Error).message}` };
  }
}

/**
 * Compares a published manifest with a new one. Breaking changes are those that can break saved panels,
 * alerts or connection settings, because every connection follows the published manifest.
 */
export function compareManifests(
  prev: Manifest | undefined,
  next: Manifest
): { breaking: string[]; changes: string[] } {
  const breaking: string[] = [];
  const changes: string[] = [];
  if (!prev) {
    return { breaking, changes: ['First publish'] };
  }
  const prevQueries = new Map(prev.queries.map((q) => [q.id, q]));
  const nextQueries = new Map(next.queries.map((q) => [q.id, q]));
  for (const [id, pq] of prevQueries) {
    const nq = nextQueries.get(id);
    if (!nq) {
      breaking.push(`Query "${id}" removed: panels and alerts using it will fail`);
      continue;
    }
    const nextParams = new Map((nq.params ?? []).map((p) => [p.key, p]));
    for (const p of pq.params ?? []) {
      const np = nextParams.get(p.key);
      if (!np) {
        breaking.push(`Query "${id}": param "${p.key}" removed`);
      } else if ((np.type ?? 'string') !== (p.type ?? 'string')) {
        breaking.push(`Query "${id}": param "${p.key}" changed from ${p.type ?? 'string'} to ${np.type ?? 'string'}`);
      }
    }
    for (const p of nq.params ?? []) {
      if (!(pq.params ?? []).some((x) => x.key === p.key)) {
        changes.push(`Query "${id}": param "${p.key}" added`);
      }
    }
    const nextFields = new Map((nq.frame?.fields ?? []).map((f) => [f.name, f]));
    for (const f of pq.frame?.fields ?? []) {
      const nf = nextFields.get(f.name);
      if (!nf) {
        breaking.push(`Query "${id}": column "${f.name}" removed`);
      } else if ((nf.type ?? 'string') !== (f.type ?? 'string')) {
        breaking.push(`Query "${id}": column "${f.name}" changed from ${f.type ?? 'string'} to ${nf.type ?? 'string'}`);
      }
    }
    if (JSON.stringify(pq.request) !== JSON.stringify(nq.request)) {
      changes.push(`Query "${id}": request changed`);
    }
  }
  for (const id of nextQueries.keys()) {
    if (!prevQueries.has(id)) {
      changes.push(`Query "${id}" added`);
    }
  }
  const prevFields = new Map((prev.connection?.fields ?? []).map((f) => [f.key, f]));
  for (const f of next.connection?.fields ?? []) {
    const pf = prevFields.get(f.key);
    if (!pf) {
      changes.push(`Connection field "${f.key}" added`);
    } else if ((pf.type ?? 'string') !== (f.type ?? 'string')) {
      breaking.push(
        `Connection field "${f.key}" changed from ${pf.type ?? 'string'} to ${f.type ?? 'string'}: existing values may not fit`
      );
    }
  }
  for (const key of prevFields.keys()) {
    if (!(next.connection?.fields ?? []).some((f) => f.key === key)) {
      breaking.push(`Connection field "${key}" removed: values saved in connections are ignored`);
    }
  }
  const prevAuth = prev.auth?.types ?? ['none'];
  const nextAuth = next.auth?.types ?? ['none'];
  for (const a of prevAuth) {
    if (!nextAuth.includes(a) && a !== 'none') {
      breaking.push(`Auth type "${a}" removed: connections using it stop authenticating`);
    }
  }
  if (urlType(prev) !== urlType(next) || prev.url?.value !== next.url?.value) {
    (urlType(prev) !== urlType(next) ? breaking : changes).push(
      `Base URL changed (${urlType(prev)} → ${urlType(next)}${next.url?.value ? `: ${next.url.value}` : ''})`
    );
  }
  if (prev.description !== next.description) {
    changes.push('Description changed');
  }
  return { breaking, changes };
}

export const SAMPLE_MANIFESTS = [httpbin, jsonplaceholder, grafanaStack] as unknown as Manifest[];

export const BLANK_MANIFEST: Omit<Manifest, 'name'> = {
  schemaVersion: SCHEMA_VERSION,
  kind: 'http',
  description: 'What this API provides',
  url: { type: 'input', placeholder: 'https://api.example.com' },
  auth: { types: ['none', 'bearer'] },
  connection: { fields: [] },
  queries: [{ id: 'items', label: 'Items', request: { path: '/items' } }],
};
