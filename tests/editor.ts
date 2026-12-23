import type { Locator, Page } from '@playwright/test';

/** The manifest editor's code editor (the Definition tab). */
export const definitionEditor = (page: Page): Locator => page.locator('.monaco-editor').first();

/**
 * Replaces the whole manifest definition with `text`. Pass single-line JSON: the editor's
 * auto-indent and bracket closing rewrite typed newlines. The editor reports typed text on blur, so
 * callers move focus away (or click Save draft / Publish) before asserting on the parsed result.
 */
export async function replaceDefinition(page: Page, text: string) {
  await definitionEditor(page).click();
  await page.keyboard.press('ControlOrMeta+A');
  await page.keyboard.press('Delete');
  await page.keyboard.insertText(text);
}
