import { readFileSync } from 'fs';
import { join } from 'path';

import { SAMPLE_MANIFESTS } from './manifest';
import { MANIFEST_SCHEMA, schemaErrors, validateSchema } from './manifestSchema';

describe('manifest schema', () => {
  it('is the copy the backend embeds', () => {
    const backend = readFileSync(join(__dirname, '../../pkg/manifest/manifest.schema.json'), 'utf8');
    expect(JSON.parse(backend)).toEqual(MANIFEST_SCHEMA);
  });

  it('accepts every bundled sample', () => {
    for (const sample of SAMPLE_MANIFESTS) {
      expect(schemaErrors(sample)).toEqual([]);
    }
  });

  // The same cases and messages as TestValidateSchema in pkg/manifest/schema_test.go (MAN-NFR-02).
  it.each([
    ['valid', { $schema: 'x', queries: [{ id: 'a', request: { path: '/a' } }] }, []],
    [
      'every unknown property, sorted',
      { queriess: [], queries: [{ id: 'a', reqest: {} }] },
      ['/: unknown property "queriess"', '/queries/0: unknown property "reqest"'],
    ],
    ['missing required', { queries: [{ label: 'x' }] }, ['/queries/0: missing property "id"']],
    ['wrong type', { queries: [], description: 5 }, ['/description: must be string']],
    [
      'union type',
      { queries: [], connection: { fields: [{ key: 'k', default: {} }] } },
      ['/connection/fields/0/default: must be array or boolean or number or string'],
    ],
    [
      'enum',
      { queries: [{ id: 'a', frame: { fields: [{ name: 'n', path: '$', type: 'date' }] } }] },
      ['/queries/0/frame/fields/0/type: must be one of "string", "number", "boolean", "time"'],
    ],
    ['other keyword', { queries: [], schemaVersion: 0 }, ['/schemaVersion: is not valid (minimum)']],
    [
      'pointer escaping',
      { queries: [{ id: 'a', request: { headers: { 'a/b~c': 1 } } }] },
      ['/queries/0/request/headers/a~1b~0c: must be string'],
    ],
  ])('%s', (_, manifest, want) => {
    expect(schemaErrors(manifest)).toEqual(want);
    const error = validateSchema(manifest);
    expect(error).toBe(want.length ? `manifest does not match the schema: ${want.join('; ')}` : undefined);
  });
});
