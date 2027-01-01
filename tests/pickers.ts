import type { Locator, Page } from '@playwright/test';
import { expect } from '@grafana/plugin-e2e';

/**
 * Opens a labelled Combobox and picks the option whose label is exactly `option`. An option's
 * accessible name also holds its description, so the label is matched on its own text.
 */
export async function pick(page: Page, combobox: string, option: string) {
  await page.getByRole('combobox', { name: combobox }).click();
  await page
    .getByRole('option')
    .filter({ has: page.getByText(option, { exact: true }) })
    .click();
}

/**
 * Picks a query in a panel's query row. Grafana remounts the query editor shortly after the
 * datasource is chosen, which closes a menu that is already open, so this opens it again.
 */
export async function pickQuery(page: Page, row: Locator, query: string) {
  const option = page.getByRole('option', { name: query });
  await expect(async () => {
    if (!(await option.isVisible())) {
      await row.getByRole('combobox', { name: 'Query' }).click({ timeout: 2_000 });
    }
    await option.click({ timeout: 2_000 });
  }).toPass();
}
