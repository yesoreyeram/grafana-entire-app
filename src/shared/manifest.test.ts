import { readFileSync } from 'fs';
import { join } from 'path';

import {
  checkJsonPath,
  compareManifests,
  fieldValueError,
  isNumberText,
  Manifest,
  ManifestInput,
  parseManifest,
  resolveBaseUrl,
  resolveSqlTarget,
  SAMPLE_MANIFESTS,
  SQL_DRIVERS,
  templateReferences,
  urlType,
} from './manifest';

const base: Manifest = {
  name: 'orders',
  connection: { fields: [{ key: 'tenant', label: 'Tenant', type: 'string', default: 'acme' }] },
  auth: { types: ['basic', 'bearer'] },
  queries: [
    {
      id: 'orders',
      label: 'Orders',
      params: [{ key: 'status', label: 'Status', type: 'select' }],
      request: { path: '/orders' },
      frame: { fields: [{ name: 'id', path: '$.id', type: 'number' }] },
    },
  ],
} as Manifest;

const clone = (m: Manifest): Manifest => JSON.parse(JSON.stringify(m));

interface ValidationCase {
  name: string;
  manifest?: unknown;
  text?: string;
  error?: string;
  errorPrefix?: string;
}

// Shared with TestSharedValidationFixtures in pkg/manifest/request_rules_test.go: both validators give every case
// the same result, word for word (MAN-NFR-02).
const sharedCases: ValidationCase[] = JSON.parse(
  readFileSync(join(__dirname, '../../pkg/manifest/testdata/validation.json'), 'utf8')
).cases;

describe('shared validation fixtures', () => {
  it('has cases', () => {
    expect(sharedCases.length).toBeGreaterThan(0);
  });

  it.each(sharedCases.map((c) => [c.name, c] as const))('%s', (_, c) => {
    const { error } = parseManifest(c.text ?? JSON.stringify(c.manifest));
    if (c.errorPrefix) {
      expect(error?.startsWith(c.errorPrefix)).toBe(true);
    } else {
      expect(error).toBe(c.error);
    }
  });
});

describe('parseManifest', () => {
  const withQueries = (count: number, id: (i: number) => string) =>
    JSON.stringify({ queries: Array.from({ length: count }, (_, i) => ({ id: id(i), request: { path: '/a' } })) });

  it.each([
    [undefined, 'manifest is empty'],
    ['{"queries":[]}', 'manifest has no queries: add at least one to queries'],
    ['{"queries":[{"id":"a"},{"id":"a"}]}', 'query id "a" is used twice'],
    [withQueries(201, () => ''), 'a manifest can have at most 200 queries, not 201'],
    [
      '{"queries":[{"id":"a","params":[{"key":"config.token"}]}]}',
      'query "a" params: key "config.token" is reserved: param keys can\'t start with "config." or "__"',
    ],
    [
      '{"queries":[{"id":"a","params":[{"key":"__from"}]}]}',
      'query "a" params: key "__from" is reserved: param keys can\'t start with "config." or "__"',
    ],
  ])('rejects %p', (text, error) => {
    expect(parseManifest(text).error).toBe(error);
  });

  it('rejects a manifest over the size limit', () => {
    const text = `{"description":"${'x'.repeat(256 * 1024)}"}`;
    expect(parseManifest(text).error).toBe(`manifest is larger than 256 KiB (${text.length} bytes)`);
  });

  it('accepts the most queries allowed', () => {
    expect(parseManifest(withQueries(200, (i) => `q${i}`)).error).toBeUndefined();
  });

  it('returns no manifest when its shape is wrong', () => {
    expect(parseManifest('{"queries":{}}')).toEqual({
      error: 'manifest does not match the schema: /queries: must be array',
    });
  });

  it('accepts a valid manifest', () => {
    expect(parseManifest(JSON.stringify(base))).toEqual({ manifest: base });
  });

  it('accepts every bundled sample', () => {
    for (const sample of SAMPLE_MANIFESTS) {
      expect(parseManifest(JSON.stringify(sample)).error).toBeUndefined();
    }
  });

  it('bundles one sql sample per driver (SQL-FR-09)', () => {
    const sql = SAMPLE_MANIFESTS.filter((m) => m.kind === 'sql');
    expect(sql.map((m) => m.driver).sort()).toEqual([...SQL_DRIVERS].sort());
    for (const m of sql) {
      expect(m.name).toBe(`${m.driver}-sample`);
      expect(m.queries.map((q) => q.id)).toEqual(['series', 'tables', 'sessions']);
    }
  });
});

describe('resolveSqlTarget (UI-FR-14)', () => {
  it.each([
    [
      'host, port and database',
      'postgres',
      { host: 'db.internal', port: 6432, database: 'shop' },
      'db.internal:6432/shop',
    ],
    ['the standard port when none is set', 'mysql', { host: 'db', database: 'shop' }, 'db:3306/shop'],
    ['an empty port as unset', 'mssql', { host: 'db', port: '' }, 'db:1433'],
    ['IPv6 hosts in brackets', 'clickhouse', { host: '::1', port: 9440 }, '[::1]:9440'],
    ['the ClickHouse secure port when TLS is on (SQL-FR-14)', 'clickhouse', { host: 'ch' }, 'ch:9440'],
    ['the ClickHouse plain port when TLS is off', 'clickhouse', { host: 'ch', tlsMode: 'disable' }, 'ch:9000'],
    ['one port for both TLS modes on postgres', 'postgres', { host: 'db', tlsMode: 'verify-full' }, 'db:5432'],
    ['nothing without a host', 'postgres', { database: 'shop' }, ''],
    ['nothing for a blank host', 'postgres', { host: '  ' }, ''],
  ] as const)('shows %s', (_label, driver, target, want) => {
    expect(resolveSqlTarget(driver, target)).toBe(want);
  });
});

describe('resolveBaseUrl', () => {
  it('uses the connection URL in input mode', () => {
    expect(urlType(base)).toBe('input');
    expect(resolveBaseUrl(base, 'https://api.example.com')).toBe('https://api.example.com');
  });

  it('returns the fixed URL in static mode', () => {
    const m = { ...base, url: { type: 'static', value: 'https://saas.example.com' } } as Manifest;
    expect(resolveBaseUrl(m, 'ignored')).toBe('https://saas.example.com');
  });

  it('fills template parts from config, then defaults, then a placeholder', () => {
    const m = {
      ...base,
      url: { type: 'template', value: 'https://${config.tenant}.example.com/${config.region}' },
    } as Manifest;
    expect(resolveBaseUrl(m, undefined, { tenant: 'blue', region: 'eu' })).toBe('https://blue.example.com/eu');
    expect(resolveBaseUrl(m, undefined)).toBe('https://acme.example.com/{region}');
  });
});

interface CompareCase {
  name: string;
  prev?: Manifest;
  next: Manifest;
  breaking: string[];
  security: string[];
  changes: string[];
}

// Shared with TestSharedCompareFixtures in pkg/manifest/compare_test.go: the editor's publish check and the summary
// the server records with each revision say the same thing (AUD-FR-01).
const compareCases: CompareCase[] = JSON.parse(
  readFileSync(join(__dirname, '../../pkg/manifest/testdata/compare.json'), 'utf8')
).cases;

describe('shared compare fixtures', () => {
  it('has cases', () => {
    expect(compareCases.length).toBeGreaterThan(0);
  });

  it.each(compareCases.map((c) => [c.name, c] as const))('%s', (_, c) => {
    expect(compareManifests(c.prev, c.next)).toEqual({
      breaking: c.breaking,
      security: c.security,
      changes: c.changes,
    });
  });
});

describe('compareManifests', () => {
  it('reports the first publish', () => {
    expect(compareManifests(undefined, base)).toEqual({ breaking: [], security: [], changes: ['First publish'] });
  });

  it('reports no changes for an identical manifest', () => {
    expect(compareManifests(base, clone(base))).toEqual({ breaking: [], security: [], changes: [] });
  });

  it('flags removed queries, params, columns, fields and auth types as breaking', () => {
    const next = clone(base);
    next.queries[0].params = [];
    next.queries[0].frame = { fields: [] };
    next.connection = { fields: [] };
    next.auth = { types: ['bearer'] };
    const { breaking } = compareManifests(base, next);
    expect(breaking).toEqual(
      expect.arrayContaining([
        'Query "orders": param "status" removed',
        'Query "orders": column "id" removed',
        'Connection field "tenant" removed: values saved in connections are ignored',
        'Auth type "basic" removed: connections using it stop authenticating',
      ])
    );
  });

  it('flags type changes as breaking and additions as non-breaking', () => {
    const next = clone(base);
    next.queries[0].frame!.fields![0].type = 'string';
    next.queries.push({
      id: 'customers',
      label: 'Customers',
      request: { path: '/customers' },
    } as Manifest['queries'][0]);
    const result = compareManifests(base, next);
    expect(result.breaking).toEqual(['Query "orders": column "id" changed from number to string']);
    expect(result.changes).toEqual(['Query "customers" added']);
  });

  it('reports a SQL change and flags a driver change as breaking (SQL-FR-01)', () => {
    const sql = {
      schemaVersion: 1,
      kind: 'sql',
      driver: 'postgres',
      name: 'db',
      queries: [{ id: 'q', sql: 'SELECT 1' }],
    } as Manifest;
    const next = clone(sql);
    next.driver = 'mysql';
    next.queries[0].sql = 'SELECT 2';
    expect(compareManifests(sql, next)).toEqual({
      breaking: ['Driver changed (postgres → mysql): connections point at a database of another kind'],
      security: [],
      changes: ['Query "q": SQL changed'],
    });
  });

  it.each([
    [undefined, 'time_series', 'format changed from table to time_series'],
    ['time_series', 'table', 'format changed from time_series to table'],
  ] as const)('flags a format change from %s to %s as breaking (SQL-FR-06)', (from, to, message) => {
    const sql = {
      schemaVersion: 1,
      kind: 'sql',
      driver: 'postgres',
      name: 'db',
      queries: [{ id: 'q', sql: 'SELECT 1', format: from }],
    } as Manifest;
    const next = clone(sql);
    next.queries[0].format = to;
    expect(compareManifests(sql, next)).toEqual({
      breaking: [`Query "q": ${message}: panels built on its columns may break`],
      security: [],
      changes: [],
    });
  });

  it('treats an explicit table format like no format', () => {
    const sql = {
      schemaVersion: 1,
      kind: 'sql',
      driver: 'postgres',
      name: 'db',
      queries: [{ id: 'q', sql: 'SELECT 1' }],
    } as Manifest;
    const next = clone(sql);
    next.queries[0].format = 'table';
    expect(compareManifests(sql, next)).toEqual({ breaking: [], security: [], changes: [] });
  });

  it('treats a URL mode change as breaking', () => {
    const next = { ...clone(base), url: { type: 'static', value: 'https://x.io' } } as Manifest;
    expect(compareManifests(base, next).breaking[0]).toMatch(/^Base URL changed \(input → static/);
  });
});

describe('templateReferences', () => {
  it.each([
    [undefined, []],
    ['/plain', []],
    ['/users/${id}', ['id']],
    ['${a}-${config.b}/${__from:ms}', ['a', 'config.b', '__from:ms']],
    ['$id ${ } ${', [' ']],
  ])('lists the references in %p', (template, refs) => {
    expect(templateReferences(template)).toEqual(refs);
  });

  it('reports the first unknown reference with a hint (MAN-FR-12)', () => {
    const m = clone(base);
    m.queries[0].request!.path = '/orders/${config.tenant}/${status}/${missing}';
    expect(parseManifest(JSON.stringify(m)).error).toBe(
      'query "orders": request.path: unknown reference ${missing}: declare it as a param of this query, ' +
        'or use ${config.<key>} of a declared connection field, ${__from}, ${__to}, ${__from:ms} or ${__to:ms}'
    );
  });
});

describe('checkJsonPath', () => {
  it.each(['', ' \t', '$', '$.a.b', '$.*', '$[*]', `$['a b']["c"][0][-1]`, '$[key]'])('accepts %p', (path) => {
    expect(checkJsonPath(path)).toBeUndefined();
  });

  it.each([
    ['a', 'path "a" must start with $'],
    ['$.', 'path "$." has an empty name after . (.. is not supported)'],
    ['$..a', 'path "$..a" has an empty name after . (.. is not supported)'],
    ['$.a[', 'path "$.a[" has an unclosed ['],
    [`$[ '' ]`, `path "$[ '' ]" has an empty []`],
    ['$[0]a', 'path "$[0]a": expected . or [ at "a"'],
    ['$a', 'path "$a": expected . or [ at "a"'],
  ])('rejects %p', (path, error) => {
    expect(checkJsonPath(path)).toBe(error);
  });
});

describe('isNumberText (MAN-FR-19)', () => {
  it.each([
    ['0', true],
    ['-3.5', true],
    ['2.5E-4', true],
    [' 42 ', true],
    ['\t5\n', true],
    ['\u00a05', false],
    ['', false],
    ['01', false],
    ['.5', false],
    ['5.', false],
    ['+1', false],
    ['0x10', false],
    ['Infinity', false],
    ['$limit', false],
  ])('%p -> %p', (text, expected) => {
    expect(isNumberText(text)).toBe(expected);
  });
});

describe('fieldValueError (MAN-FR-19)', () => {
  it.each<[string, ManifestInput, string | undefined, string | undefined]>([
    ['empty', { key: 'n', type: 'number' }, '', undefined],
    ['unset', { key: 'n', type: 'number' }, undefined, undefined],
    ['number', { key: 'n', type: 'number' }, '50', undefined],
    ['not a number', { key: 'n', label: 'Page size', type: 'number' }, 'many', 'Page size must be a number'],
    ['option', { key: 'r', type: 'select', options: ['eu', 'us'] }, 'us', undefined],
    [
      'dropped option',
      { key: 'r', label: 'Region', type: 'select', options: ['eu', 'us'] },
      'apac',
      'Region: "apac" is no longer one of the options; choose another',
    ],
    ['select without options', { key: 'r', type: 'select' }, 'any', undefined],
    ['text', { key: 't' }, 'anything', undefined],
  ])('%s', (_, field, value, expected) => {
    expect(fieldValueError(field, value)).toBe(expected);
  });
});
