import '@testing-library/jest-dom/vitest';
import { configure } from '@testing-library/react';
import { afterEach } from 'vitest';
import { LOCALE_STORAGE_KEY, registerExternalLocale } from '@/lib/i18n';
import { enUS } from '@/lib/locales/en-US';
import { resetRuntimeStores } from '@/lib/runtime-stores';

// Preload lazy en-US locale dictionary synchronously in Vitest unit tests
// (test setup is never bundled by `vite build`).
registerExternalLocale('en-US', enUS);

configure({ asyncUtilTimeout: 8000 });

afterEach(() => {
  resetRuntimeStores();
  try {
    window.localStorage.removeItem(LOCALE_STORAGE_KEY);
  } catch {
    // ignore
  }
});
