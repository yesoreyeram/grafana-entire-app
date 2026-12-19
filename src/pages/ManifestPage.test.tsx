import { BLANK_MANIFEST } from '../shared/manifest';
import { bodyText, hasUnsavedChanges } from './ManifestPage';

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
