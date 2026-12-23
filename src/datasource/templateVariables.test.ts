import type { ScopedVars } from '@grafana/data';
import type { TemplateSrv } from '@grafana/runtime';

import { expandArrayElement, isSingleVariableRef, resolveParams, variableParamKeys } from './templateVariables';

type Format = Parameters<TemplateSrv['replace']>[2];

const variables: Record<string, string | string[] | Record<string, string>> = {
  region: 'eu-west',
  city: 'Paris, France',
  ids: ['1', '2'],
  names: ['Smith, John', 'Doe, Jane'],
  empty: [],
  host: { name: 'db-1' },
};

const formats: Record<string, (v: string[]) => string> = {
  csv: (v) => v.join(','),
  pipe: (v) => v.join('|'),
};

function applyFormat(value: string | string[], format: Format): string {
  if (typeof format === 'function') {
    return format(value, undefined, undefined);
  }
  return formats[format ?? 'csv']([value].flat());
}

// A small stand-in for Grafana's TemplateSrv.replace: the three syntaxes, ${v.path}, an explicit
// format that wins over the caller's, and unknown variables left as written.
const replace: TemplateSrv['replace'] = (target = '', _scopedVars?: ScopedVars, format?: Format) =>
  target.replace(
    /\$(\w+)|\[\[(\w+)(?::(\w+))?\]\]|\$\{(\w+)(?:\.([^:}]+))?(?::([^}]+))?\}/g,
    (match, plain, bracket, bracketFmt, braced, path, bracedFmt) => {
      const name = plain ?? bracket ?? braced;
      let value = variables[name];
      if (value === undefined) {
        return match;
      }
      if (path) {
        value = (value as Record<string, string>)[path];
      }
      return applyFormat(value as string | string[], bracketFmt ?? bracedFmt ?? format);
    }
  );

describe('isSingleVariableRef', () => {
  it.each([
    ['$ids', true],
    ['${ids}', true],
    ['${host.name}', true],
    ['${ids:csv}', true],
    ['[[ids]]', true],
    ['[[ids:pipe]]', true],
    ['prefix-$ids', false],
    ['$ids$region', false],
    ['$ids ', false],
    ['literal', false],
    ['$', false],
    ['', false],
  ])('%p -> %p', (value, expected) => {
    expect(isSingleVariableRef(value)).toBe(expected);
  });
});

describe('expandArrayElement', () => {
  it.each<[string, string[]]>([
    ['us-east', ['us-east']],
    ['a,b', ['a,b']],
    ['$region', ['eu-west']],
    ['$city', ['Paris, France']],
    ['${ids}', ['1', '2']],
    ['[[names]]', ['Smith, John', 'Doe, Jane']],
    ['${host.name}', ['db-1']],
    ['$empty', []],
    ['prefix-$region', ['prefix-eu-west']],
    ['prefix-$ids', ['prefix-1,2']],
    ['$region/$city', ['eu-west/Paris, France']],
    ['${ids:pipe}', ['1|2']],
    ['$unknown', ['$unknown']],
  ])('%p -> %p', (element, expected) => {
    expect(expandArrayElement(element, {}, replace)).toEqual(expected);
  });
});

describe('resolveParams', () => {
  it('keeps string params as interpolated strings', () => {
    expect(resolveParams({ q: '$city', ids: '$ids', plain: 'x' }, {}, replace)).toEqual({
      q: 'Paris, France',
      ids: '1,2',
      plain: 'x',
    });
  });

  it('flattens array params without splitting values on commas', () => {
    expect(resolveParams({ names: ['$names', 'Roe, Rick', '$ids'] }, {}, replace)).toEqual({
      names: ['Smith, John', 'Doe, Jane', 'Roe, Rick', '1', '2'],
    });
  });

  it('passes scoped vars through to the template service', () => {
    const spy = jest.fn<string, Parameters<TemplateSrv['replace']>>((t = '') => t);
    const scoped: ScopedVars = { region: { text: 'eu', value: 'eu' } };
    resolveParams({ a: 'x', b: ['y'] }, scoped, spy);
    expect(spy.mock.calls.every(([, vars]) => vars === scoped)).toBe(true);
  });
});

describe('variableParamKeys (MAN-FR-19)', () => {
  it('lists the params whose value or any element refers to a dashboard variable', () => {
    expect(
      variableParamKeys({
        status: '$status',
        tags: ['a', '${tags:csv}'],
        path: 'x-[[env]]',
        plain: 'open',
        list: ['a'],
      })
    ).toEqual(['status', 'tags', 'path']);
  });

  it('is empty when no param uses a variable', () => {
    expect(variableParamKeys({ status: 'open', tags: ['a', 'b'], price: '5' })).toEqual([]);
  });
});
