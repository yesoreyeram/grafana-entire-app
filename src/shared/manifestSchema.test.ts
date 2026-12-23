import { execFileSync } from 'child_process';
import { readFileSync } from 'fs';
import { join } from 'path';

import { SAMPLE_MANIFESTS } from './manifest';
import { checkSchema, MANIFEST_SCHEMA, schemaError, schemaErrors } from './manifestSchema';

describe('manifest schema', () => {
  it('is the copy the backend embeds', () => {
    const backend = readFileSync(join(__dirname, '../../pkg/manifest/manifest.schema.json'), 'utf8');
    expect(JSON.parse(backend)).toEqual(MANIFEST_SCHEMA);
  });

  it('is what the precompiled validator was generated from (SEC-NFR-06)', () => {
    const script = join(__dirname, '../../scripts/manifest-validator.mjs');
    expect(() => execFileSync(process.execPath, [script, '--check'], { stdio: 'pipe' })).not.toThrow();
  });

  it('is checked without generating code at runtime (SEC-NFR-06)', () => {
    const generated = readFileSync(join(__dirname, 'generated/validateManifest.js'), 'utf8');
    expect(generated).not.toMatch(/\beval\(|new Function|require\(|\bimport\b/);
  });

  it('accepts every bundled sample', () => {
    for (const sample of SAMPLE_MANIFESTS) {
      expect(schemaErrors(sample)).toEqual([]);
    }
  });

  // The same cases and messages as TestValidateSchema in pkg/manifest/schema_test.go (MAN-NFR-02).
  // The last column is the shape subset that parseManifest reports before its rules.
  it.each<[string, unknown, string[], string[]]>([
    ['valid', { $schema: 'x', queries: [{ id: 'a', request: { path: '/a' } }] }, [], []],
    [
      'every unknown property, sorted',
      { queriess: [], queries: [{ id: 'a', reqest: {} }] },
      ['/: unknown property "queriess"', '/queries/0: unknown property "reqest"'],
      ['/: unknown property "queriess"', '/queries/0: unknown property "reqest"'],
    ],
    ['missing required', { queries: [{ label: 'x' }] }, ['/queries/0: missing property "id"'], []],
    ['wrong type', { queries: [], description: 5 }, ['/description: must be string'], ['/description: must be string']],
    [
      'union type',
      { queries: [], connection: { fields: [{ key: 'k', default: {} }] } },
      ['/connection/fields/0/default: must be array or boolean or number or string'],
      ['/connection/fields/0/default: must be array or boolean or number or string'],
    ],
    [
      'enum',
      { queries: [{ id: 'a', frame: { fields: [{ name: 'n', path: '$', type: 'date' }] } }] },
      ['/queries/0/frame/fields/0/type: must be one of "string", "number", "boolean", "time"'],
      [],
    ],
    ['other keyword', { queries: [], schemaVersion: 0 }, ['/schemaVersion: is not valid (minimum)'], []],
    [
      'pointer escaping',
      { queries: [{ id: 'a', request: { headers: { 'a/b~c': 1 } } }] },
      ['/queries/0/request/headers/a~1b~0c: must be string'],
      ['/queries/0/request/headers/a~1b~0c: must be string'],
    ],
    [
      'shape and other together',
      { queries: [{ label: 'x', params: 'p' }] },
      ['/queries/0/params: must be array', '/queries/0: missing property "id"'],
      ['/queries/0/params: must be array'],
    ],
  ])('%s', (_, manifest, want, shape) => {
    expect(schemaErrors(manifest)).toEqual(want);
    expect(checkSchema(manifest).shape).toEqual(shape);
  });

  it('joins violations into one error', () => {
    expect(schemaError([])).toBeUndefined();
    expect(schemaError(['/a: x', '/b: y'])).toBe('manifest does not match the schema: /a: x; /b: y');
  });
});
