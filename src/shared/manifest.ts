// Manifest types (mirror pkg/manifest/manifest.go) and helpers shared by the
// app (registry pages) and the nested datasource (connections).
import httpbin from '../samples/httpbin.manifest.json';
import jsonplaceholder from '../samples/jsonplaceholder.manifest.json';
import grafanaStack from '../samples/grafana-stack.manifest.json';
import postgresSample from '../samples/postgres-sample.manifest.json';
import mysqlSample from '../samples/mysql-sample.manifest.json';
import mssqlSample from '../samples/mssql-sample.manifest.json';
import clickhouseSample from '../samples/clickhouse-sample.manifest.json';
import { checkSchema, schemaError } from './manifestSchema';

/** Quotes a value in a validation message the way quote in pkg/manifest/messages.go does (MAN-NFR-02). */
const quote = (value: string) => JSON.stringify(value);

/** Empty or only JSON whitespace, as isBlank in pkg/manifest/messages.go. */
export const isBlank = (text: string | undefined) => !text || /^[ \t\r\n]*$/.test(text);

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
  /** Where a secret connection field may be sent (AUTH-FR-10); a secret without one can't be referenced. */
  placement?: SecretPlacement;
}

/** The request positions a secret connection field may fill (AUTH-FR-10); mirrors Placement in pkg/manifest/placement.go. */
export interface SecretPlacement {
  headers?: string[];
  query?: string[];
  /** The body of a POST request. */
  body?: boolean;
  /** A bound parameter of a sql manifest's statement. */
  sql?: boolean;
}

export interface ManifestRequest {
  method?: string;
  path: string;
  query?: Record<string, string>;
  headers?: Record<string, string>;
  body?: string;
}

/** Epoch units a time field can declare (HTTP-FR-11); mirrors nanosPerUnit in pkg/plugin/epoch.go. */
export type EpochUnit = 's' | 'ms' | 'us' | 'ns';

export interface ManifestField {
  name: string;
  path: string;
  type?: string;
  /** The epoch unit of a time field's numbers; detected from the value when absent (HTTP-FR-09, HTTP-FR-11). */
  unit?: EpochUnit;
}

export interface ManifestQuery {
  id: string;
  label?: string;
  params?: ManifestInput[];
  /** The HTTP call of an http query; without one, the query calls the base URL with GET. */
  request?: ManifestRequest;
  /** The statement template of a sql query (SQL-FR-01). */
  sql?: string;
  /** How a sql query's rows become frames (SQL-FR-06); table when absent. */
  format?: SqlResultFormat;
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

/** Result formats of a sql query (SQL-FR-06); mirrors FormatTable and FormatTimeSeries in pkg/manifest/manifest.go. */
export type SqlResultFormat = 'table' | 'time_series';

/** The database a sql manifest talks to (SQL-FR-01); mirrors drivers in pkg/manifest/kind_rules.go. */
export type SqlDriver = 'postgres' | 'mysql' | 'mssql' | 'clickhouse';
export const SQL_DRIVERS: SqlDriver[] = ['postgres', 'mysql', 'mssql', 'clickhouse'];

/** Names of the databases each driver talks to, for display. */
export const SQL_DRIVER_LABELS: Record<SqlDriver, string> = {
  postgres: 'PostgreSQL',
  mysql: 'MySQL',
  mssql: 'SQL Server',
  clickhouse: 'ClickHouse',
};

/** Each driver's standard port, as defaultPorts in pkg/sqlconn/endpoint.go. */
export const SQL_DEFAULT_PORTS: Record<SqlDriver, number> = {
  postgres: 5432,
  mysql: 3306,
  mssql: 1433,
  clickhouse: 9000,
};

/**
 * Ports that replace SQL_DEFAULT_PORTS when TLS is on, as defaultTLSPorts in
 * pkg/sqlconn/endpoint.go (SQL-FR-14): ClickHouse serves TLS on its secure native port.
 */
export const SQL_DEFAULT_TLS_PORTS: Partial<Record<SqlDriver, number>> = {
  clickhouse: 9440,
};

/** The port a sql connection uses when it sets none: TLS is on unless the mode is `disable`. */
export function defaultSqlPort(driver: SqlDriver, tlsMode?: string): number {
  const tlsPort = tlsMode === 'disable' ? undefined : SQL_DEFAULT_TLS_PORTS[driver];
  return tlsPort ?? SQL_DEFAULT_PORTS[driver];
}

/** Where a sql connection points: its host, port, database and TLS settings (SQL-FR-02). */
export interface SqlTarget {
  host?: string;
  port?: number | string;
  database?: string;
  tlsMode?: string;
}

/**
 * The database a sql connection reaches, for display: host:port/database, with the driver's
 * standard port for the TLS mode when none is set and IPv6 hosts in brackets. Empty when the host isn't set.
 */
export function resolveSqlTarget(driver: SqlDriver, target: SqlTarget = {}) {
  const host = target.host?.trim();
  if (!host) {
    return '';
  }
  const port = String(target.port ?? '').trim() || String(defaultSqlPort(driver, target.tlsMode));
  const address = `${host.includes(':') ? `[${host}]` : host}:${port}`;
  return target.database ? `${address}/${target.database}` : address;
}

export interface Manifest {
  /** Format version (MAN-FR-16); manifests without one are migrated to SCHEMA_VERSION. */
  schemaVersion?: number;
  kind?: ManifestKind;
  /** Required when kind is sql; not used by http manifests. */
  driver?: SqlDriver;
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
    return `path ${quote(path)} must start with /`;
  }
  if (/[?#]/.test(path)) {
    return `path ${quote(path)} can't contain ? or #: put query parameters in request.query`;
  }
  if (path.includes('\\')) {
    return `path ${quote(path)} can't contain a backslash`;
  }
  if (path.split('/').some((seg) => seg === '.' || seg === '..')) {
    return `path ${quote(path)} can't contain . or .. segments`;
  }
  return undefined;
}

/** An HTTP token (RFC 9110, section 5.6.2): visible ASCII except delimiters, as isToken in pkg/manifest. */
const HTTP_TOKEN = /^[A-Za-z0-9!#$%&'*+\-.^_`|~]+$/;

/** Rejects header names that are empty, not an HTTP token or reserved, as CheckHeader in pkg/manifest. */
function checkHeader(name: string): string | undefined {
  if (!name) {
    return `header names can't be empty`;
  }
  if (!HTTP_TOKEN.test(name)) {
    return `header ${quote(name)} is not a valid header name: use letters, digits and !#$%&'*+-.^_\`|~`;
  }
  const lower = name.toLowerCase();
  if (DENIED_HEADERS.has(lower) || lower.startsWith('x-grafana-')) {
    return `header ${quote(name)} can't be set by a manifest`;
  }
  return undefined;
}

const BODY_TEMPLATE_ERROR = 'body must be JSON with each ${...} inside a string or used as a whole value';

/**
 * Whether a JSON body template can be rendered safely (SEC-FR-10), as checkBodyTemplate in
 * pkg/manifest/jsonbody.go: with each reference inside a string replaced by nothing and each other
 * reference by null, it is valid JSON, and no reference follows a backslash inside a string.
 */
function checkBody(body: string): string | undefined {
  if (body === '') {
    return undefined;
  }
  let inString = false;
  let escaped = false;
  let rendered = '';
  let last = 0;
  const scan = (text: string) => {
    for (const c of text) {
      if (escaped) {
        escaped = false;
      } else if (inString && c === '\\') {
        escaped = true;
      } else if (c === '"') {
        inString = !inString;
      }
    }
  };
  for (const m of body.matchAll(/\$\{[^}]+\}/g)) {
    const literal = body.slice(last, m.index);
    scan(literal);
    if (escaped) {
      return BODY_TEMPLATE_ERROR;
    }
    rendered += literal + (inString ? '' : 'null');
    last = m.index + m[0].length;
  }
  rendered += body.slice(last);
  try {
    JSON.parse(rendered);
  } catch {
    return BODY_TEMPLATE_ERROR;
  }
  return undefined;
}

/**
 * Checks one request template against the same rules as the backend (HTTP-FR-03, SEC-FR-04, SEC-FR-10):
 * GET or POST only, a path that stays under the base URL, a body that is JSON with each reference in a
 * safe position, and no reserved headers.
 */
export function validateRequest(where: string, request: ManifestRequest | undefined): string | undefined {
  if (!request) {
    return undefined;
  }
  if (request.method && !ALLOWED_METHODS.includes(request.method.toUpperCase())) {
    return `${where}: method ${quote(request.method)} is not allowed: queries can only use GET or POST`;
  }
  const pathError = checkPath(request.path ?? '');
  if (pathError) {
    return `${where}: ${pathError}`;
  }
  const bodyError = checkBody(request.body ?? '');
  if (bodyError) {
    return `${where}: ${bodyError}`;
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
    return `auth.types: ${quote(unsupported)} is not supported: use none, basic, bearer or apiKey`;
  }
  const where = auth?.apiKey?.in;
  const location = where?.toLowerCase() ?? '';
  if (location !== '' && location !== 'header' && location !== 'query') {
    return `auth.apiKey.in must be header or query, not ${quote(where ?? '')}`;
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

/** How much of a refused value an error repeats, as maxQuotedValue in pkg/manifest/input_values.go. */
const MAX_QUOTED_VALUE = 64;

/** Keeps an error readable when a refused value is long, as shorten in pkg/manifest/input_values.go. */
function shorten(text: string): string {
  const chars = [...text];
  return chars.length <= MAX_QUOTED_VALUE ? text : chars.slice(0, MAX_QUOTED_VALUE).join('') + '…';
}

/**
 * Refuses a number input's default that isn't one number (MAN-FR-22), as checkNumberDefault in
 * pkg/manifest/input_rules.go: every query would otherwise fail the value check (MAN-FR-19).
 * A JSON number or number text such as "10" is accepted.
 */
function numberDefaultError(d: ManifestInput['default']): string | undefined {
  if (Array.isArray(d)) {
    return 'default must be one number, not a list';
  }
  const text = defaultValues(d).find((v) => v !== '' && !isNumberText(v));
  return text === undefined ? undefined : `default must be a number, not ${quote(shorten(text))}`;
}

function checkInput(input: ManifestInput, types: InputType[]): string | undefined {
  const t = input.type ?? 'string';
  if (!types.includes(t)) {
    return `type ${quote(input.type ?? '')} is not supported: use ${types.join(', ')}`;
  }
  if (t === 'secret' && input.default !== undefined && input.default !== null) {
    return `a secret can't have a default`;
  }
  if (t === 'number') {
    const error = numberDefaultError(input.default);
    if (error) {
      return error;
    }
  }
  if ((t === 'select' || t === 'multiselect') && (input.options ?? []).length > 0) {
    const outside = defaultValues(input.default).find((d) => !input.options!.includes(d));
    if (outside !== undefined) {
      return `default ${quote(outside)} is not one of the options`;
    }
  }
  return undefined;
}

function checkInputList(where: string, inputs: ManifestInput[] | undefined, types: InputType[]): string | undefined {
  const seen = new Set<string>();
  for (const input of inputs ?? []) {
    if (isBlank(input.key)) {
      return `${where}: every input needs a key`;
    }
    if (seen.has(input.key)) {
      return `${where}: key ${quote(input.key)} is used twice`;
    }
    seen.add(input.key);
    const error = checkInput(input, types);
    if (error) {
      return `${where}: ${quote(input.key)}: ${error}`;
    }
  }
  return undefined;
}

/** Param keys may not start with these: they name connection fields and the built-in time range (SEC-FR-11). */
const RESERVED_PARAM_PREFIXES = ['config.', '__'];

/** Refuses reserved param keys; mirrors validateParamKeys in pkg/manifest/input_rules.go (SEC-FR-11). */
function checkParamKeys(where: string, params: ManifestInput[] | undefined): string | undefined {
  const reserved = (params ?? []).find((p) => RESERVED_PARAM_PREFIXES.some((prefix) => p.key?.startsWith(prefix)));
  return reserved === undefined
    ? undefined
    : `${where}: key ${quote(reserved.key)} is reserved: param keys can't start with "config." or "__"`;
}

function checkQueryParams(q: Manifest['queries'][number]): string | undefined {
  const where = `query ${quote(q.id)} params`;
  return checkInputList(where, q.params, QUERY_PARAM_TYPES) ?? checkParamKeys(where, q.params);
}

/**
 * Checks connection fields and query params with the same rules as validateInputs in
 * pkg/manifest/input_rules.go (MAN-FR-03, MAN-FR-07, SEC-FR-11).
 */
export function validateInputs(manifest: Manifest): string | undefined {
  return (
    checkInputList('connection.fields', manifest.connection?.fields, CONNECTION_FIELD_TYPES) ??
    manifest.queries.map(checkQueryParams).find(Boolean)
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

/** Where a template's value lands; mirrors Position in pkg/manifest/placement.go. */
type Position =
  { kind: 'baseURL' | 'path' | 'sql' } | { kind: 'query' | 'header'; name: string } | { kind: 'body'; method?: string };

/** One rendered part of a manifest: its text, where errors say it is and which part of the request it fills. */
interface Template {
  where: string;
  text: string | undefined;
  position: Position;
}

/** The values of a map in key order, as mapTemplates in pkg/manifest/reference_rules.go. */
function mapTemplates(where: string, values: Record<string, string> | undefined, kind: 'query' | 'header'): Template[] {
  return Object.keys(values ?? {})
    .sort()
    .map((name) => ({ where: `${where}.${name}`, text: values![name], position: { kind, name } }));
}

/** The rendered parts of a request: path, query values, header values and body. */
function requestTemplates(where: string, request: ManifestRequest | undefined): Template[] {
  if (!request) {
    return [];
  }
  return [
    { where: `${where}.path`, text: request.path, position: { kind: 'path' } },
    ...mapTemplates(`${where}.query`, request.query, 'query'),
    ...mapTemplates(`${where}.headers`, request.headers, 'header'),
    { where: `${where}.body`, text: request.body, position: { kind: 'body', method: request.method } },
  ];
}

/** Everything the runtime renders, in the order templates in pkg/manifest/reference_rules.go lists it. */
function manifestTemplates(manifest: Manifest): Template[] {
  const url: Template[] =
    urlType(manifest) === 'template'
      ? [{ where: 'url.value', text: manifest.url?.value, position: { kind: 'baseURL' } }]
      : [];
  return [
    ...url,
    ...requestTemplates('health', manifest.health),
    ...manifest.queries.flatMap((q) => [
      ...requestTemplates(`query ${quote(q.id)}: request`, q.request),
      { where: `query ${quote(q.id)}: sql`, text: q.sql, position: { kind: 'sql' } as const },
    ]),
  ];
}

function checkRequestReferences(
  where: string,
  request: ManifestRequest | undefined,
  scope: ReferenceScope
): string | undefined {
  return requestTemplates(where, request)
    .map((t) => checkReferences(t.where, t.text, scope))
    .find(Boolean);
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

/** A query's request and SQL, in the order validateReferences in pkg/manifest/reference_rules.go checks them. */
function validateQueryReferences(q: ManifestQuery, scope: ReferenceScope): string | undefined {
  return (
    checkRequestReferences(`query ${quote(q.id)}: request`, q.request, scope) ??
    checkReferences(`query ${quote(q.id)}: sql`, q.sql, scope)
  );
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
      .map((q) => validateQueryReferences(q, { fields, params: keySet(q.params), builtins: true }))
      .find(Boolean)
  );
}

/** Names a position in an error, as Position.String in pkg/manifest/placement.go. */
function describePosition(position: Position): string {
  switch (position.kind) {
    case 'path':
      return 'the URL path';
    case 'query':
      return `query parameter ${quote(position.name)}`;
    case 'header':
      return `header ${quote(position.name)}`;
    case 'body':
      return 'the request body';
    case 'sql':
      return 'the SQL statement';
    default:
      return 'the base URL';
  }
}

const sameHeader = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

/** Whether the placement lists the position; the base URL and the path never are. */
function placementNames(placement: SecretPlacement | undefined, position: Position): boolean {
  switch (position.kind) {
    case 'query':
      return (placement?.query ?? []).includes(position.name);
    case 'header':
      return (placement?.headers ?? []).some((name) => sameHeader(name, position.name));
    case 'body':
      return !!placement?.body;
    case 'sql':
      return !!placement?.sql;
    default:
      return false;
  }
}

/** What a placement allows, in the order it is documented, as positions in pkg/manifest/placement.go. */
function placementPositions(placement: SecretPlacement | undefined): Position[] {
  const positions: Position[] = [
    ...(placement?.headers ?? []).map((name) => ({ kind: 'header' as const, name })),
    ...(placement?.query ?? []).map((name) => ({ kind: 'query' as const, name })),
  ];
  if (placement?.body) {
    positions.push({ kind: 'body' });
  }
  if (placement?.sql) {
    positions.push({ kind: 'sql' });
  }
  return positions;
}

/** Which part of the connection's authentication fills a header or query parameter, as authOwns in pkg/manifest/placement.go. */
function authOwner(auth: Manifest['auth'], position: Position): string | undefined {
  if (position.kind !== 'header' && position.kind !== 'query') {
    return undefined;
  }
  const isHeader = position.kind === 'header';
  if (isHeader && ['authorization', 'proxy-authorization'].includes(position.name.toLowerCase())) {
    return `is set by the connection's authentication`;
  }
  const key = apiKeyPosition(auth);
  if (!auth?.types?.includes('apiKey') || position.kind !== key.kind) {
    return undefined;
  }
  const isKey = isHeader ? sameHeader(position.name, key.name) : position.name === key.name;
  return isKey ? `carries the connection's API key` : undefined;
}

/** Refuses positions the manifest's kind doesn't have, as checkPlacementKind in pkg/manifest/placement.go. */
function placementKindError(manifest: Manifest, placement: SecretPlacement): string | undefined {
  if (manifest.kind !== 'sql') {
    return placement.sql ? 'placement.sql is only used by sql manifests' : undefined;
  }
  const parts: Array<[string, boolean]> = [
    ['headers', (placement.headers ?? []).length > 0],
    ['query', (placement.query ?? []).length > 0],
    ['body', !!placement.body],
  ];
  const part = parts.find(([, isSet]) => isSet);
  return part
    ? `placement.${part[0]} is only used by http manifests: a sql manifest's secrets go in placement.sql`
    : undefined;
}

function placementHeaderError(auth: Manifest['auth'], name: string): string | undefined {
  const invalid = checkHeader(name);
  if (invalid) {
    return `placement.headers: ${invalid}`;
  }
  const owner = authOwner(auth, { kind: 'header', name });
  return owner && `placement.headers: header ${quote(name)} ${owner}`;
}

function placementQueryError(auth: Manifest['auth'], name: string): string | undefined {
  if (name === '') {
    return `placement.query: query parameter names can't be empty`;
  }
  const owner = authOwner(auth, { kind: 'query', name });
  return owner && `placement.query: query parameter ${quote(name)} ${owner}`;
}

function fieldPlacementError(manifest: Manifest, field: ManifestInput): string | undefined {
  const { placement } = field;
  if (placement === undefined) {
    return undefined;
  }
  if (field.type !== 'secret') {
    return 'placement is only used by secret fields: remove it or set type to secret';
  }
  return (
    placementKindError(manifest, placement) ??
    (placement.headers ?? []).map((name) => placementHeaderError(manifest.auth, name)).find(Boolean) ??
    (placement.query ?? []).map((name) => placementQueryError(manifest.auth, name)).find(Boolean)
  );
}

/** Checks what each connection field declares, as validatePlacements in pkg/manifest/placement.go (AUTH-FR-10). */
export function validatePlacements(manifest: Manifest): string | undefined {
  for (const field of manifest.connection?.fields ?? []) {
    const error = fieldPlacementError(manifest, field);
    if (error) {
      return `connection.fields: ${quote(field.key)}: ${error}`;
    }
  }
  return undefined;
}

/** Why a secret field can't be used at a position, as CheckSecretPosition in pkg/manifest/placement.go. */
function secretPositionError(manifest: Manifest, field: ManifestInput, position: Position): string | undefined {
  if (!placementNames(field.placement, position) || authOwner(manifest.auth, position)) {
    return `secret field ${quote(field.key)} can't be used in ${describePosition(position)}: a secret goes only in a header, query value, POST body or SQL parameter listed in its "placement"`;
  }
  if (position.kind === 'body' && position.method?.toUpperCase() !== 'POST') {
    return `secret field ${quote(field.key)} can't be used in the body of a GET request: set method to POST`;
  }
  return undefined;
}

/**
 * Checks that templates use each secret field only where its placement allows, as validateSecretPositions in
 * pkg/manifest/placement.go (AUTH-FR-10).
 */
export function validateSecretPositions(manifest: Manifest): string | undefined {
  const secrets = new Map(
    (manifest.connection?.fields ?? []).filter((f) => f.type === 'secret').map((f) => [CONFIG_PREFIX + f.key, f])
  );
  for (const { where, text, position } of manifestTemplates(manifest)) {
    for (const ref of templateReferences(text)) {
      const field = secrets.get(ref);
      const error = field && secretPositionError(manifest, field, position);
      if (error) {
        return `${where}: ${error}`;
      }
    }
  }
  return undefined;
}

/** The first auth type that sets the Authorization header, as authorizationAuthType in pkg/manifest/auth_rules.go. */
function authorizationAuthType(auth: Manifest['auth']): string | undefined {
  const key = apiKeyPosition(auth);
  const keySetsIt = key.kind === 'header' && sameHeader(key.name, 'authorization');
  return auth?.types?.find((t) => t === 'basic' || t === 'bearer' || (t === 'apiKey' && keySetsIt));
}

/**
 * Refuses a request that sets the Authorization header in a manifest whose authentication can set it too, as
 * validateAuthorizationHeader in pkg/manifest/auth_rules.go (AUTH-BIND-12).
 */
export function validateAuthorizationHeader(manifest: Manifest): string | undefined {
  const authType = authorizationAuthType(manifest.auth);
  const header =
    authType &&
    manifestTemplates(manifest).find(
      ({ position }) => position.kind === 'header' && sameHeader(position.name, 'authorization')
    );
  return header
    ? `${header.where}: auth type ${quote(authType)} sets this header too: remove the header from the request, or the type from auth.types`
    : undefined;
}

const trimPathSpace = (s: string) => s.replace(/^[ \t\r\n]+|[ \t\r\n]+$/g, '');
const trimQuotes = (s: string) => s.replace(/^['"]+|['"]+$/g, '');

/** Checks the name after a dot, as parseDotSegment in pkg/manifest/jsonpath.go; returns the error or the rest. */
function checkDotSegment(path: string, rest: string): { error?: string; rest: string } {
  const end = rest.search(/[.[]/);
  const name = end === -1 ? rest : rest.slice(0, end);
  if (name === '') {
    return { error: `path ${quote(path)} has an empty name after . (.. is not supported)`, rest: '' };
  }
  return { rest: rest.slice(name.length) };
}

/** Checks ['key'], [n] or [*] after the opening bracket, as parseBracketSegment in pkg/manifest/jsonpath.go. */
function checkBracketSegment(path: string, rest: string): { error?: string; rest: string } {
  const end = rest.indexOf(']');
  if (end === -1) {
    return { error: `path ${quote(path)} has an unclosed [`, rest: '' };
  }
  if (trimQuotes(trimPathSpace(rest.slice(0, end))) === '') {
    return { error: `path ${quote(path)} has an empty []`, rest: '' };
  }
  return { rest: rest.slice(end + 1) };
}

/**
 * Checks a JSONPath of the supported subset ($, .key, ['key'], [n] and [*]; empty means $) with the same rules and
 * messages as CheckPath in pkg/manifest/jsonpath.go (MAN-FR-21).
 */
export function checkJsonPath(path: string | undefined): string | undefined {
  const trimmed = trimPathSpace(path ?? '');
  if (trimmed === '') {
    return undefined;
  }
  if (!trimmed.startsWith('$')) {
    return `path ${quote(path ?? '')} must start with $`;
  }
  let rest = trimmed.slice(1);
  while (rest.length > 0) {
    let step: { error?: string; rest: string };
    if (rest[0] === '.') {
      step = checkDotSegment(path ?? '', rest.slice(1));
    } else if (rest[0] === '[') {
      step = checkBracketSegment(path ?? '', rest.slice(1));
    } else {
      return `path ${quote(path ?? '')}: expected . or [ at ${quote(rest)}`;
    }
    if (step.error) {
      return step.error;
    }
    rest = step.rest;
  }
  return undefined;
}

/** A query's frame.rows, then each field's path, as Frame.validate in pkg/manifest/frame_rules.go. */
function validateFrame(frame: ManifestQuery['frame']): string | undefined {
  const rowsError = checkJsonPath(frame?.rows);
  if (rowsError) {
    return `frame.rows: ${rowsError}`;
  }
  const fields = frame?.fields ?? [];
  for (let i = 0; i < fields.length; i++) {
    const fieldError = checkJsonPath(fields[i].path);
    if (fieldError) {
      return `frame.fields[${i}].path: ${fieldError}`;
    }
    if (fields[i].unit !== undefined && fields[i].type !== 'time') {
      return `frame.fields[${i}].unit: only a time field has a unit`;
    }
  }
  return undefined;
}

/**
 * Every query's frame paths are valid JSONPath (MAN-FR-21) and only time fields declare an epoch unit (HTTP-FR-11), as
 * validateFrames in pkg/manifest/frame_rules.go.
 */
export function validateFrames(manifest: Manifest): string | undefined {
  for (const q of manifest.queries) {
    const error = validateFrame(q.frame);
    if (error) {
      return `query ${quote(q.id)}: ${error}`;
    }
  }
  return undefined;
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

// The JSON number grammar, as jsonNumber in pkg/manifest/input_values.go (MAN-FR-19).
const JSON_NUMBER = /^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$/;

/** Whether text, trimmed of JSON whitespace, is a JSON number, as IsNumberText in pkg/manifest/input_values.go. */
export function isNumberText(text: string): boolean {
  return JSON_NUMBER.test(text.replace(/^[ \t\r\n]+|[ \t\r\n]+$/g, ''));
}

/**
 * Why a connection field's stored value doesn't fit its type, or undefined when it fits (MAN-FR-19).
 * The backend refuses queries and Save & test with such a value (checkFieldValues in
 * pkg/plugin/values.go); a manifest can drop an option a connection still uses.
 */
export function fieldValueError(field: ManifestInput, value: string | undefined): string | undefined {
  if (value === undefined || value === '' || field.type === 'secret') {
    return undefined;
  }
  const label = field.label ?? field.key;
  if (field.type === 'number' && !isNumberText(value)) {
    return `${label} must be a number`;
  }
  const options = field.options ?? [];
  if (field.type === 'select' && options.length > 0 && !options.includes(value)) {
    return `${label}: "${value}" is no longer one of the options; choose another`;
  }
  return undefined;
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
 * The schema check has already made sure schemaVersion is a whole number and kind a string.
 */
export function validateFormat(manifest: Manifest): string | undefined {
  const version = manifest.schemaVersion;
  if (version !== undefined) {
    if (version < 1) {
      return `schemaVersion must be a whole number of at least 1, not ${version}`;
    }
    if (version > SCHEMA_VERSION) {
      return `schemaVersion ${version} is newer than this plugin supports (${SCHEMA_VERSION}): upgrade the Entire plugin`;
    }
  }
  const kind = manifest.kind;
  if (kind === undefined) {
    if (version !== undefined) {
      return 'kind must be http or sql: every manifest with a schemaVersion declares its kind';
    }
  } else if (!MANIFEST_KINDS.includes(kind)) {
    return `kind must be http or sql, not ${quote(kind)}`;
  }
  const count = manifest.queries?.length ?? 0;
  if (count > MAX_QUERIES) {
    return `a manifest can have at most ${MAX_QUERIES} queries, not ${count}`;
  }
  return undefined;
}

/** At least one query, each with a unique id (MAN-FR-06), as validateQueryIDs in pkg/manifest/manifest.go. */
export function validateQueryIds(manifest: Manifest): string | undefined {
  const ids = (manifest.queries ?? []).map((q) => q.id);
  if (ids.length === 0) {
    return 'manifest has no queries: add at least one to queries';
  }
  if (ids.some((id) => !id)) {
    return 'every query needs an id';
  }
  const dupe = ids.find((id, i) => ids.indexOf(id) !== i);
  return dupe === undefined ? undefined : `query id ${quote(dupe)} is used twice`;
}

const DRIVER_CHOICES = 'postgres, mysql, mssql or clickhouse';

/** An http manifest has no driver and no SQL, as validateHTTPShape in pkg/manifest/kind_rules.go. */
function validateHttpShape(manifest: Manifest): string | undefined {
  if (manifest.driver) {
    return 'driver is only used by sql manifests: remove it or set kind to sql';
  }
  for (const q of manifest.queries) {
    if (q.sql) {
      return `query ${quote(q.id)}: sql is only used by sql manifests: describe the call in request`;
    }
    if (q.format) {
      return `query ${quote(q.id)}: format is only used by sql manifests: remove it and shape the result in frame`;
    }
  }
  return undefined;
}

/** A sql manifest names a known driver and has no url, auth or health (an empty auth counts as absent). */
function validateSqlParts(manifest: Manifest): string | undefined {
  if (!manifest.driver) {
    return `driver is required when kind is sql: use ${DRIVER_CHOICES}`;
  }
  if (!SQL_DRIVERS.includes(manifest.driver)) {
    return `driver must be ${DRIVER_CHOICES}, not ${quote(manifest.driver)}`;
  }
  const auth = manifest.auth;
  const present: Array<[string, boolean]> = [
    ['url', manifest.url !== undefined],
    ['auth', (auth?.types ?? []).length > 0 || !!auth?.apiKey?.in || !!auth?.apiKey?.name],
    ['health', manifest.health !== undefined],
  ];
  const part = present.find(([, isSet]) => isSet);
  return part ? `${part[0]} is only used by http manifests: remove it from this sql manifest` : undefined;
}

/** Every query of a sql manifest has a statement and no request or frame (SQL-FR-12), as validateSQLShape in pkg/manifest/kind_rules.go. */
function validateSqlQueries(manifest: Manifest): string | undefined {
  for (const q of manifest.queries) {
    if (q.request !== undefined) {
      return `query ${quote(q.id)}: request is only used by http manifests: write the statement in sql`;
    }
    if (q.frame?.rows || (q.frame?.fields ?? []).length > 0) {
      return `query ${quote(q.id)}: frame is only used by http manifests: a sql query's fields come from its columns`;
    }
    if (isBlank(q.sql)) {
      return `query ${quote(q.id)} needs sql: the statement it runs`;
    }
  }
  return undefined;
}

/**
 * The manifest only uses the parts of the format its kind runs (MAN-FR-15, SQL-FR-01), as validateKind in
 * pkg/manifest/kind_rules.go. A manifest without a kind predates versioning and is an HTTP manifest.
 */
export function validateKind(manifest: Manifest): string | undefined {
  if (manifest.kind === 'sql') {
    return validateSqlParts(manifest) ?? validateSqlQueries(manifest);
  }
  return validateHttpShape(manifest);
}

/** The base URL source (MAN-FR-02), as validateURL in pkg/manifest/manifest.go. */
export function validateUrl(manifest: Manifest): string | undefined {
  const t = urlType(manifest);
  if (!['input', 'static', 'template'].includes(t)) {
    return 'url.type must be input, static or template';
  }
  if (t !== 'input' && !manifest.url?.value) {
    return `url.value is required when url.type is ${quote(t)}`;
  }
  return undefined;
}

function validateRequests(manifest: Manifest): string | undefined {
  return (
    validateRequest('health', manifest.health) ??
    manifest.queries.map((q) => validateRequest(`query ${quote(q.id)}`, q.request)).find(Boolean)
  );
}

/** Every rule, in the order validateRules in pkg/manifest/manifest.go applies them. */
function validateRules(manifest: Manifest): string | undefined {
  return (
    validateFormat(manifest) ??
    validateQueryIds(manifest) ??
    validateKind(manifest) ??
    validateUrl(manifest) ??
    validateRequests(manifest) ??
    validateAuth(manifest.auth) ??
    validateInputs(manifest) ??
    validateReferences(manifest) ??
    validateFrames(manifest) ??
    validatePlacements(manifest) ??
    validateSecretPositions(manifest) ??
    validateAuthorizationHeader(manifest)
  );
}

/**
 * Parses and validates a manifest with the same steps, in the same order and with the same messages as Parse in
 * pkg/manifest/manifest.go (MAN-NFR-02): the text is not empty, within the size limit and valid JSON; its shape
 * matches the schema (no wrong types, no unknown properties), so the rules can read it; then the rules; then every
 * other schema violation (MAN-FR-10).
 */
export function parseManifest(text?: string): { manifest?: Manifest; error?: string } {
  if (text === undefined || isBlank(text)) {
    return { error: 'manifest is empty' };
  }
  const size = utf8Length(text);
  if (size > MAX_MANIFEST_BYTES) {
    return { error: `manifest is larger than ${MAX_MANIFEST_BYTES / 1024} KiB (${size} bytes)` };
  }
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch (e) {
    return { error: `manifest is not valid JSON: ${(e as Error).message}` };
  }
  const schema = checkSchema(value);
  const shapeError = schemaError(schema.shape);
  if (shapeError) {
    return { error: shapeError };
  }
  const manifest = value as Manifest;
  const error = validateRules(manifest) ?? schemaError(schema.other);
  return error ? { manifest, error } : { manifest };
}

/** Whether every saved query or connection must set the input itself: it is required and has no default (REG-FR-18). */
function mustBeSet(input: ManifestInput): boolean {
  const { default: value } = input;
  const hasDefault = Array.isArray(value) ? value.length > 0 : value !== undefined && value !== null && value !== '';
  return !!input.required && !hasDefault;
}

/**
 * What changes between a published manifest and the next one. Breaking changes can break saved panels, alerts or
 * connection settings; security-relevant ones affect where credentials go or what requests may omit (AUTH-FR-16).
 */
export interface ManifestDiff {
  breaking: string[];
  security: string[];
  changes: string[];
}

/** Whether publishing needs a confirmation: something breaks or is security-relevant (AUTH-UI-02). */
export const needsReview = (diff?: ManifestDiff) => !!diff && diff.breaking.length + diff.security.length > 0;

/** Requests that were refused without the input now run, as compareRequired in pkg/manifest/compare_security.go. */
function compareRequired(subject: string, prev: ManifestInput, next: ManifestInput): string[] {
  return prev.required && !next.required
    ? [`${subject} is no longer required: requests can run without a value for it`]
    : [];
}

/** The header or query parameter that carries the API key, as apiKeyPosition in pkg/manifest/compare_security.go. */
function apiKeyPosition(auth: Manifest['auth']): { kind: 'header' | 'query'; name: string } {
  const inQuery = auth?.apiKey?.in?.toLowerCase() === 'query';
  return {
    kind: inQuery ? 'query' : 'header',
    name: auth?.apiKey?.name || (inQuery ? 'api_key' : 'X-API-Key'),
  };
}

/** Lists a moved API key, as compareAPIKey in pkg/manifest/compare_security.go. */
function compareAPIKey(prev: Manifest['auth'], next: Manifest['auth']): Partial<ManifestDiff> {
  if (!prev?.types?.includes('apiKey') || !next?.types?.includes('apiKey')) {
    return {};
  }
  const [from, to] = [apiKeyPosition(prev), apiKeyPosition(next)];
  const sameName = to.kind === 'header' ? sameHeader(from.name, to.name) : from.name === to.name;
  if (from.kind === to.kind && sameName) {
    return {};
  }
  const message = `API key moved from ${describePosition(from)} to ${describePosition(to)}`;
  return to.kind === 'query'
    ? { security: [`${message}: keys saved in connections will appear in URLs and access logs`] }
    : { changes: [message] };
}

/** Whether connections can hold a credential that requests send, as offersCredential in pkg/manifest/compare_security.go. */
const offersCredential = (m: Manifest) =>
  (m.auth?.types ?? []).some((t) => t !== 'none') ||
  (m.connection?.fields ?? []).some((f) => placementPositions(f.placement).length > 0);

/** A URL up to its query or fragment; a ? or # inside a ${placeholder} belongs to the placeholder. */
const DESTINATION_PART = /^(?:\$\{[^}]+\}|[^?#])*/;
/** A scheme's own port, written out. */
const DEFAULT_PORT = /^(?:(https:\/\/(?:\$\{[^}]+\}|[^/{}])*):443|(http:\/\/(?:\$\{[^}]+\}|[^/{}])*):80)(\/|$)/;

/** The scheme, host, effective port and path of a base URL or its template, as urlDestination in pkg/manifest/compare_security.go. */
const urlDestination = (value = '') =>
  (DESTINATION_PART.exec(value)?.[0] ?? '').replace(
    DEFAULT_PORT,
    (_, https = '', http = '', end = '') => https + http + end
  );

/** Lists a changed base URL: security-relevant when connections send their credentials to another destination. */
function compareBaseURL(prev: Manifest, next: Manifest): Partial<ManifestDiff> {
  const [from, to] = [urlType(prev), urlType(next)];
  if (from === to && prev.url?.value === next.url?.value) {
    return {};
  }
  const message = `Base URL changed (${from} → ${to}${next.url?.value ? `: ${next.url.value}` : ''})`;
  if (from !== to) {
    return { breaking: [message] };
  }
  const moved = urlDestination(prev.url?.value) !== urlDestination(next.url?.value);
  return moved && offersCredential(next) ? { security: [message] } : { changes: [message] };
}

/** The positions a secret field gains or loses (AUTH-FR-16), as comparePlacement in pkg/manifest/compare.go. */
function comparePlacements(key: string, prev: SecretPlacement | undefined, next: SecretPlacement | undefined) {
  const missingFrom = (other: SecretPlacement | undefined) => (position: Position) => !placementNames(other, position);
  const gained = placementPositions(next).filter(missingFrom(prev));
  const describeGain = (p: Position) => `Connection field "${key}": secret can now be sent in ${describePosition(p)}`;
  return {
    breaking: placementPositions(prev)
      .filter(missingFrom(next))
      .map((p) => `Connection field "${key}": secret can no longer be sent in ${describePosition(p)}`),
    // A query parameter puts the secret in URLs and access logs.
    security: gained.filter((p) => p.kind === 'query').map(describeGain),
    changes: gained.filter((p) => p.kind !== 'query').map(describeGain),
  };
}

/**
 * Compares a published manifest with a new one, which every connection follows once published. Compare in
 * pkg/manifest/compare.go gives the same messages in the same order.
 */
export function compareManifests(prev: Manifest | undefined, next: Manifest): ManifestDiff {
  const breaking: string[] = [];
  const security: string[] = [];
  const changes: string[] = [];
  if (!prev) {
    return { breaking, security, changes: ['First publish'] };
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
      if (np && mustBeSet(np) && !mustBeSet(p)) {
        breaking.push(`Query "${id}": param "${p.key}" must now be set: saved queries without a value will fail`);
      }
      if (np) {
        security.push(...compareRequired(`Query "${id}": param "${p.key}"`, p, np));
      }
    }
    for (const p of nq.params ?? []) {
      if (!(pq.params ?? []).some((x) => x.key === p.key)) {
        if (mustBeSet(p)) {
          breaking.push(`Query "${id}": required param "${p.key}" added: saved queries don't set it and will fail`);
        } else {
          changes.push(`Query "${id}": param "${p.key}" added`);
        }
      }
    }
    const nextFields = new Map((nq.frame?.fields ?? []).map((f) => [f.name, f]));
    for (const f of pq.frame?.fields ?? []) {
      const nf = nextFields.get(f.name);
      if (!nf) {
        breaking.push(`Query "${id}": column "${f.name}" removed`);
      } else if ((nf.type ?? 'string') !== (f.type ?? 'string')) {
        breaking.push(`Query "${id}": column "${f.name}" changed from ${f.type ?? 'string'} to ${nf.type ?? 'string'}`);
      } else if ((nf.unit ?? '') !== (f.unit ?? '')) {
        changes.push(
          `Query "${id}": column "${f.name}" unit changed from ${f.unit ?? 'detected'} to ${nf.unit ?? 'detected'}`
        );
      }
    }
    if (JSON.stringify(pq.request) !== JSON.stringify(nq.request)) {
      changes.push(`Query "${id}": request changed`);
    }
    if (pq.sql !== nq.sql) {
      changes.push(`Query "${id}": SQL changed`);
    }
    const prevFormat = pq.format ?? 'table';
    const nextFormat = nq.format ?? 'table';
    if (prevFormat !== nextFormat) {
      breaking.push(
        `Query "${id}": format changed from ${prevFormat} to ${nextFormat}: panels built on its columns may break`
      );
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
    if (!pf && mustBeSet(f)) {
      breaking.push(`Required connection field "${f.key}" added: connections fail until it is set`);
    } else if (!pf) {
      changes.push(`Connection field "${f.key}" added`);
    } else if ((pf.type ?? 'string') !== (f.type ?? 'string')) {
      breaking.push(
        `Connection field "${f.key}" changed from ${pf.type ?? 'string'} to ${f.type ?? 'string'}: existing values may not fit`
      );
    }
    if (pf && mustBeSet(f) && !mustBeSet(pf)) {
      breaking.push(`Connection field "${f.key}" must now be set: connections without a value will fail`);
    }
    if (pf) {
      security.push(...compareRequired(`Connection field "${f.key}"`, pf, f));
    }
    const placement = comparePlacements(f.key, pf?.placement, f.placement);
    breaking.push(...placement.breaking);
    security.push(...placement.security);
    changes.push(...placement.changes);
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
  for (const part of [compareAPIKey(prev.auth, next.auth), compareBaseURL(prev, next)]) {
    breaking.push(...(part.breaking ?? []));
    security.push(...(part.security ?? []));
    changes.push(...(part.changes ?? []));
  }
  if (prev.driver !== next.driver) {
    breaking.push(
      `Driver changed (${prev.driver ?? 'none'} → ${next.driver ?? 'none'}): connections point at a database of another kind`
    );
  }
  if (prev.description !== next.description) {
    changes.push('Description changed');
  }
  return { breaking, security, changes };
}

/** Samples offered by Add samples: http APIs, and one sql manifest per driver (SQL-FR-09). */
export const SAMPLE_MANIFESTS = [
  httpbin,
  jsonplaceholder,
  grafanaStack,
  postgresSample,
  mysqlSample,
  mssqlSample,
  clickhouseSample,
] as unknown as Manifest[];

export const BLANK_MANIFEST: Omit<Manifest, 'name'> = {
  schemaVersion: SCHEMA_VERSION,
  kind: 'http',
  description: 'What this API provides',
  url: { type: 'input', placeholder: 'https://api.example.com' },
  auth: { types: ['none', 'bearer'] },
  connection: { fields: [] },
  queries: [{ id: 'items', label: 'Items', request: { path: '/items' } }],
};
