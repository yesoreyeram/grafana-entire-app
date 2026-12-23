import { readdirSync, readFileSync } from 'fs';
import { join, relative, resolve } from 'path';

// Catalog rules checked by @grafana/plugin-validator on the packaged zip and the source (CI-FR-03).
// Checking them here fails `mise run test` before the slower build-and-validate CI job does.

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

interface PackageJSON {
  pnpm?: { auditConfig?: { ignoreGhsas?: string[] } };
}

// react-router before 7.18.3 has advisories rated high (GHSA-x8j4-g9rr-8j87, ReDoS in matchPath)
// and moderate, which the validator's osv-scanner reports from pnpm-lock.yaml. 5.x comes only with
// @grafana/ui's react-router-dom 5, which the validator attributes to Grafana.
const MIN_REACT_ROUTER = [7, 18, 3];
// parse5 before 8.1.1 crashes on crafted HTML (CVE-2026-133245); the plugin validator's osv-scanner
// fails the package on it, though only jsdom in the unit tests uses it.
const MIN_PARSE5 = [8, 1, 1];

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

function lockedVersions(lockfile: string, name: string): string[] {
  const pattern = new RegExp(`^  ${name}@(\\d+\\.\\d+\\.\\d+)[(:]`, 'gm');
  return [...new Set([...lockfile.matchAll(pattern)].map((match) => match[1]))];
}

function isBefore(version: string, minimum: number[]): boolean {
  const parts = version.split('.').map(Number);
  const index = parts.findIndex((part, i) => part !== minimum[i]);
  return index !== -1 && parts[index] < minimum[index];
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

  describe('dependencies', () => {
    const lockfile = readFileSync(join(ROOT, 'pnpm-lock.yaml'), 'utf8');

    it('locks react-router 6 or 7 only at a version without known advisories', () => {
      const versions = lockedVersions(lockfile, 'react-router');
      const vulnerable = versions.filter((v) => !v.startsWith('5.') && isBefore(v, MIN_REACT_ROUTER));

      expect(versions.length).toBeGreaterThan(0);
      expect(vulnerable).toEqual([]);
    });

    it('locks parse5 only at a version without known advisories', () => {
      const versions = lockedVersions(lockfile, 'parse5');

      expect(versions.length).toBeGreaterThan(0);
      expect(versions.filter((v) => isBefore(v, MIN_PARSE5))).toEqual([]);
    });

    it('lists every ignored advisory in docs/security/audit-exceptions.md', () => {
      const pkg = readJSON<PackageJSON>(join(ROOT, 'package.json'));
      const exceptions = readFileSync(join(ROOT, 'docs', 'security', 'audit-exceptions.md'), 'utf8');
      const ignored = pkg.pnpm?.auditConfig?.ignoreGhsas ?? [];

      expect(ignored.filter((ghsa) => !exceptions.includes(ghsa))).toEqual([]);
    });
  });
});
