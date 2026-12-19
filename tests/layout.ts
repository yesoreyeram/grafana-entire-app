import { test, expect } from '@grafana/plugin-e2e';
import type { Page } from '@playwright/test';

// Shared checks for UI-NFR-02: every page works in light and dark themes at 1280 px without
// horizontal scroll. layout.light.spec.ts and layout.dark.spec.ts run them once per theme,
// because the theme is a worker-scoped option that can only be set per file.

export type Theme = 'light' | 'dark';

const APP = '/a/yesoreyeram-entire-app';
const MIN_SUPPORTED_WIDTH = 1280;

interface Overflow {
  /** Scroll containers from <main> up to the document that scroll sideways: "tag scrollWidth>clientWidth". */
  scrollers: string[];
  /** Elements in <main>, not inside their own scroll or clip container, that end past the viewport. */
  pastEdge: string[];
}

function measureOverflow(page: Page): Promise<Overflow> {
  return page.evaluate(() => {
    const describe = (el: Element) => `${el.tagName.toLowerCase()}.${String(el.className).split(' ')[0]}`;
    const main = document.querySelector('main');
    const scrollers: string[] = [];
    for (let el: Element | null = main; el; el = el.parentElement) {
      if (el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== 'hidden') {
        scrollers.push(`${describe(el)} ${el.scrollWidth}>${el.clientWidth}`);
      }
    }
    const root = document.scrollingElement;
    if (root && root.scrollWidth > root.clientWidth + 1) {
      scrollers.push(`document ${root.scrollWidth}>${root.clientWidth}`);
    }

    // An element inside its own scroll or clip container (a table, a code editor) is that
    // container's business; the container itself is measured on its own.
    const containedBelowMain = (el: Element) => {
      for (let a = el.parentElement; a && a !== main; a = a.parentElement) {
        if (getComputedStyle(a).overflowX !== 'visible') {
          return true;
        }
      }
      return false;
    };
    const pastEdge: string[] = [];
    for (const el of main?.querySelectorAll('*') ?? []) {
      const box = el.getBoundingClientRect();
      if (box.width > 0 && box.height > 0 && box.right > window.innerWidth + 1 && !containedBelowMain(el)) {
        pastEdge.push(`${describe(el)} right=${Math.round(box.right)}`);
      }
    }
    return { scrollers, pastEdge: pastEdge.slice(0, 5) };
  });
}

/** Relative luminance (0 dark … 1 light) of the page background, to prove which theme rendered. */
function backgroundLuminance(page: Page): Promise<number> {
  return page.evaluate(() => {
    const [r, g, b] = (getComputedStyle(document.body).backgroundColor.match(/\d+(\.\d+)?/g) ?? ['0', '0', '0'])
      .slice(0, 3)
      .map((c) => {
        const v = Number(c) / 255;
        return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  });
}

async function expectFits(page: Page, theme: Theme, what: string) {
  const luminance = await backgroundLuminance(page);
  expect(luminance, `${what}: page background should be ${theme}`)[
    theme === 'light' ? 'toBeGreaterThan' : 'toBeLessThan'
  ](0.5);
  expect(await measureOverflow(page), `${what}: no horizontal scroll at ${MIN_SUPPORTED_WIDTH} px`).toEqual({
    scrollers: [],
    pastEdge: [],
  });
}

export function describeLayout(theme: Theme) {
  test.use({ viewport: { width: MIN_SUPPORTED_WIDTH, height: 800 } });

  test.describe(`Layout in the ${theme} theme at ${MIN_SUPPORTED_WIDTH} px (UI-NFR-02)`, () => {
    test('manifests list', async ({ page }) => {
      await page.goto(`${APP}/manifests`);
      await expect(page.getByRole('main').getByRole('heading', { name: 'jsonplaceholder', exact: true })).toBeVisible();
      await expectFits(page, theme, 'manifests list');
    });

    test('manifest editor, every tab', async ({ page }) => {
      test.setTimeout(60_000);
      await page.goto(`${APP}/manifests/jsonplaceholder`);
      await expect(page.getByText('Valid manifest')).toBeVisible();
      await expectFits(page, theme, 'Definition tab');

      await page.getByRole('tab', { name: /Preview/ }).click();
      await expect(page.getByText('Connection settings')).toBeVisible();
      await expectFits(page, theme, 'Preview tab');

      await page.getByRole('tab', { name: /Test/ }).click();
      await page.getByRole('button', { name: 'Run', exact: true }).click();
      await expect(page.getByTestId('test-request')).toBeVisible({ timeout: 30_000 });
      await page.getByTestId('test-request').getByText('Request details').click();
      await expectFits(page, theme, 'Test tab with a result');

      await page.getByRole('tab', { name: /Connections/ }).click();
      await expect(page.getByRole('main').getByText('JSONPlaceholder', { exact: true })).toBeVisible();
      await expectFits(page, theme, 'Connections tab');

      await page.getByRole('tab', { name: /History/ }).click();
      await expect(page.getByRole('cell', { name: /^rev \d+/ }).first()).toBeVisible();
      await expectFits(page, theme, 'History tab');
    });

    test('new manifest', async ({ page }) => {
      await page.goto(`${APP}/manifests/new`);
      await expect(page.getByText('Connections refer to the manifest by this name')).toBeVisible();
      await expectFits(page, theme, 'new manifest');
    });

    test('connections list', async ({ page }) => {
      await page.goto(`${APP}/connections`);
      await expect(page.getByRole('main').getByText('httpbin (basic auth)')).toBeVisible();
      await expectFits(page, theme, 'connections list');
    });

    test('connection settings for static and input URLs', async ({
      gotoDataSourceConfigPage,
      readProvisionedDataSource,
      page,
    }) => {
      for (const name of ['httpbin (bearer token)', 'JSONPlaceholder']) {
        const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name });
        await gotoDataSourceConfigPage(ds.uid);
        await expect(page.getByText('Follows manifest')).toBeVisible();
        await expectFits(page, theme, `settings of ${name}`);
      }
    });

    test('new connection with a template URL and a required field', async ({
      createDataSourceConfigPage,
      page,
      selectors,
    }) => {
      // A realistic name: the generated default is one 70-character word that stretches Grafana's
      // own page header, which is not this plugin's layout.
      const configPage = await createDataSourceConfigPage({
        type: 'yesoreyeram-entire-datasource',
        name: `Grafana stack ${theme} ${Date.now()}`,
      });
      await page.getByRole('combobox', { name: 'Follows manifest' }).click();
      await configPage.getByGrafanaSelector(selectors.components.Select.option).getByText('grafana-stack').click();
      await expect(page.getByText('Stack slug is required')).toBeVisible();
      await expectFits(page, theme, 'new template-URL connection');
    });

    test('query editor', async ({ panelEditPage, readProvisionedDataSource, page }) => {
      const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
      await panelEditPage.datasource.set(ds.name);
      const row = panelEditPage.getQueryEditorRow('A');
      await row.getByRole('combobox', { name: 'Query' }).click();
      await page.getByRole('option', { name: 'Todos' }).click();
      await expect(row.getByRole('combobox', { name: /^Completed/ })).toBeVisible();
      await expectFits(page, theme, 'query editor');
    });
  });
}
