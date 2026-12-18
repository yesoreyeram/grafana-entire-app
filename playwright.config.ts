import type { PluginOptions } from '@grafana/plugin-e2e';
import { defineConfig } from '@playwright/test';
import baseConfig from './.config/playwright.config';

// Extends the scaffolded config:
// https://grafana.com/developers/plugin-tools/how-to-guides/extend-configurations#extend-the-playwright-config
export default defineConfig<PluginOptions>(baseConfig, {
  reporter: process.env.CI ? [['github'], ['html', { open: 'never' }]] : [['list'], ['html', { open: 'never' }]],
  use: {
    // Set PLAYWRIGHT_CHANNEL=chrome to use an installed Google Chrome instead of downloading Chromium.
    ...(process.env.PLAYWRIGHT_CHANNEL ? { channel: process.env.PLAYWRIGHT_CHANNEL } : {}),
  },
});
