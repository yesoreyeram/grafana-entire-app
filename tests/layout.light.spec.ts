import { test } from '@grafana/plugin-e2e';
import { describeLayout } from './layout';

// The theme is a worker-scoped option, so each theme has its own file (UI-NFR-02).
test.use({ userPreferences: { theme: 'light' } });

describeLayout('light');
