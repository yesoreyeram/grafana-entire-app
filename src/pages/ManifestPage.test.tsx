import { BLANK_MANIFEST } from '../shared/manifest';
import { bodyText, hasUnsavedChanges, nameProblem } from './ManifestPage';

const saved = { ...BLANK_MANIFEST, name: 'demo', description: 'Saved' };

describe('hasUnsavedChanges (UI-FR-10)', () => {
  it.each([
    ['untouched existing manifest', { isNew: false, newName: '', editing: false, saved }, false],
    [
      'text equal to the saved manifest',
      { isNew: false, newName: '', text: bodyText(saved), editing: false, saved },
      false,
    ],
    ['edited text', { isNew: false, newName: '', text: '{"x":1}', editing: false, saved }, true],
    ['typing not yet reported by the editor', { isNew: false, newName: '', editing: true, saved }, true],
    ['untouched new manifest', { isNew: true, newName: '', editing: false }, false],
    ['new manifest with only whitespace as name', { isNew: true, newName: '  ', editing: false }, false],
    ['new manifest with a name', { isNew: true, newName: 'my-api', editing: false }, true],
    [
      'new manifest with the blank body',
      { isNew: true, newName: '', text: bodyText(BLANK_MANIFEST), editing: false },
      false,
    ],
    ['new manifest with an edited body', { isNew: true, newName: '', text: '{}', editing: false }, true],
  ])('%s -> %p', (_label, input, want) => {
    expect(hasUnsavedChanges(input)).toBe(want);
  });
});

describe('nameProblem (MAN-FR-01, REG-FR-17)', () => {
  it.each([
    ['my-api', false, undefined],
    ['newest', false, undefined],
    ['a'.repeat(63), false, undefined],
    ['', false, /give the manifest a name/i],
    ['Bad_Name', false, /lowercase letters/],
    ['a'.repeat(64), false, /at most 63 characters/],
    ['new', false, /reserved/],
    ['my-api', true, /already exists/],
  ])('%p, taken: %p', (name, taken, want) => {
    const problem = nameProblem(name, taken);
    if (want) {
      expect(problem).toMatch(want);
    } else {
      expect(problem).toBeUndefined();
    }
  });
});
