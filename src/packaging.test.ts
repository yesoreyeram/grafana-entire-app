import { readdirSync, readFileSync } from 'fs';
import { join, relative, resolve } from 'path';

// Catalog rules checked by @grafana/plugin-validator on the packaged zip (CI-FR-03). Checking them
// here fails `mise run test` before the slower build-and-validate CI job does.

const SRC = __dirname;
const ROOT = resolve(SRC, '..');

interface PluginInclude {
  type: string;
  path?: string;
}

interface PluginJSON {
  type: string;
  includes?: PluginInclude[];
}

function readJSON<T>(file: string): T {
  return JSON.parse(readFileSync(file, 'utf8')) as T;
}

function nestedPluginFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      return nestedPluginFiles(path);
    }
    return entry.name === 'plugin.json' && dir !== SRC ? [relative(SRC, path)] : [];
  });
}

function relativeMarkdownLinks(markdown: string): string[] {
  const links = [...markdown.matchAll(/\]\(([^)\s]+)\)/g)].map((match) => match[1]);
  return links.filter((link) => !/^(https?:\/\/|#|mailto:)/.test(link));
}

describe('plugin packaging', () => {
  const app = readJSON<PluginJSON>(join(SRC, 'plugin.json'));

  it.each(nestedPluginFiles(SRC))('declares nested plugin %s with its path and type', (file) => {
    const nested = readJSON<PluginJSON>(join(SRC, file));
    const include = app.includes?.find((candidate) => candidate.path === file);

    expect(include).toBeDefined();
    expect(include?.type).toBe(nested.type);
  });

  it('README links are absolute so they work in the plugin catalog', () => {
    const readme = readFileSync(join(ROOT, 'README.md'), 'utf8');

    expect(relativeMarkdownLinks(readme)).toEqual([]);
  });

  it('LICENSE has no template placeholders', () => {
    const license = readFileSync(join(ROOT, 'LICENSE'), 'utf8');

    expect(license).not.toMatch(/\{(yyyy|name of copyright owner)\}/);
  });
});
