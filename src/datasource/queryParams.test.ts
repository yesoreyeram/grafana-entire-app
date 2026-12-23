import { ManifestInput } from '../shared/manifest';
import { effectiveValue, isVariableRef, paramError } from './queryParams';

describe('isVariableRef', () => {
  it.each([
    ['$region', true],
    ['${region}', true],
    ['${region:csv}', true],
    ['[[region]]', true],
    ['prefix-$env-suffix', true],
    ['region', false],
    ['$', false],
    ['$1', false],
    ['12', false],
    ['', false],
  ])('%p -> %p', (value, expected) => {
    expect(isVariableRef(value)).toBe(expected);
  });
});

describe('effectiveValue', () => {
  const p: ManifestInput = { key: 'limit', type: 'number', default: 10 };

  it('prefers the query value, including an empty one', () => {
    expect(effectiveValue(p, { limit: '5' })).toBe('5');
    expect(effectiveValue(p, { limit: '' })).toBe('');
  });

  it('falls back to the default as text', () => {
    expect(effectiveValue(p, {})).toBe('10');
    expect(effectiveValue({ key: 'tags', default: ['a', 'b'] }, {})).toEqual(['a', 'b']);
    expect(effectiveValue({ key: 'q' }, {})).toBeUndefined();
  });
});

describe('paramError', () => {
  const cases: Array<[string, ManifestInput, string | string[] | undefined, string | undefined]> = [
    ['required and missing', { key: 'q', label: 'Search', required: true }, undefined, 'Search is required'],
    ['required and empty', { key: 'q', required: true }, '', 'q is required'],
    ['required multiselect with no values', { key: 't', type: 'multiselect', required: true }, [], 't is required'],
    ['optional and empty', { key: 'q' }, '', undefined],
    ['number', { key: 'n', type: 'number' }, '12.5', undefined],
    ['negative number', { key: 'n', type: 'number' }, '-3', undefined],
    ['number from a variable', { key: 'n', type: 'number' }, '$limit', undefined],
    [
      'not a number',
      { key: 'n', label: 'Limit', type: 'number' },
      '12abc',
      'Limit must be a number or a dashboard variable',
    ],
    ['blank number', { key: 'n', type: 'number' }, '  ', 'n must be a number or a dashboard variable'],
    ['number the backend refuses', { key: 'n', type: 'number' }, '0x10', 'n must be a number or a dashboard variable'],
    ['leading dot', { key: 'n', type: 'number' }, '.5', 'n must be a number or a dashboard variable'],
    ['declared option', { key: 's', type: 'select', options: ['a', 'b'] }, 'b', undefined],
    ['undeclared option', { key: 's', type: 'select', options: ['a', 'b'] }, 'c', 's: "c" is not one of the options'],
    ['option from a variable', { key: 's', type: 'select', options: ['a'] }, '${env}', undefined],
    ['select without declared options', { key: 's', type: 'select' }, 'anything', undefined],
    ['multiselect mix', { key: 'm', type: 'multiselect', options: ['a', 'b'] }, ['a', '$v', 'b'], undefined],
    [
      'multiselect unknown',
      { key: 'm', type: 'multiselect', options: ['a'] },
      ['a', 'z'],
      'm: "z" is not one of the options',
    ],
    ['string is free text', { key: 'q' }, 'anything at all', undefined],
  ];

  it.each(cases)('%s', (_, p, value, expected) => {
    expect(paramError(p, value)).toBe(expected);
  });
});
