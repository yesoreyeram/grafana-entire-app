import type { Page } from '@playwright/test';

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
