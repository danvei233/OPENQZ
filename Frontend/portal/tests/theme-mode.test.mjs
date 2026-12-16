import test from 'node:test';
import assert from 'node:assert/strict';
import { useThemeMode } from '../src/mmui/composables/useThemeMode.js';

function browser(t, savedMode, prefersDark) {
  const media = Object.assign(new EventTarget(), { matches: prefersDark });
  const storage = new Map(savedMode ? [['darkMode', savedMode]] : []);
  const localStorage = {
    getItem: (key) => storage.get(key) ?? null,
    setItem: (key, value) => storage.set(key, value),
  };
  const window = Object.assign(new EventTarget(), {
    matchMedia: () => media,
    localStorage,
    requestAnimationFrame: (callback) => callback(),
  });
  const document = {
    body: { dataset: {} },
    documentElement: { dataset: {}, classList: new Set() },
  };
  document.documentElement.classList.remove = document.documentElement.classList.delete;
  globalThis.window = window;
  globalThis.document = document;
  t.after(() => {
    delete globalThis.window;
    delete globalThis.document;
  });
  return {
    document,
    storage,
    systemChange(dark) {
      media.matches = dark;
      media.dispatchEvent(new Event('change'));
    },
    storageChange(key, value) {
      if (key === null) storage.clear();
      else storage.set(key, value);
      window.dispatchEvent(Object.assign(new Event('storage'), { key, storageArea: localStorage }));
    },
  };
}

test('restores an explicit light choice when the system prefers dark', (t) => {
  const { document, storage } = browser(t, 'disabled', true);
  const theme = useThemeMode();
  const stop = theme.initThemeMode();

  assert.equal(theme.mode.value, 'light');
  assert.equal(document.documentElement.dataset.mmuiTheme, 'light');
  theme.toggleDarkMode();
  assert.equal(theme.mode.value, 'dark');
  assert.equal(document.body.dataset.mmuiTheme, 'dark');
  assert.equal(storage.get('darkMode'), 'enabled');
  stop();
});

test('follows live system changes until an explicit preference arrives from another tab', (t) => {
  const { storage, systemChange, storageChange } = browser(t, undefined, false);
  const theme = useThemeMode();
  const stop = theme.initThemeMode();

  assert.equal(theme.mode.value, 'light');
  systemChange(true);
  assert.equal(theme.mode.value, 'dark');
  assert.equal(storage.has('darkMode'), false);
  storageChange('darkMode', 'disabled');
  assert.equal(theme.mode.value, 'light');
  systemChange(false);
  systemChange(true);
  assert.equal(theme.mode.value, 'light');
  storageChange(null);
  assert.equal(theme.mode.value, 'dark');

  stop();
  systemChange(false);
  assert.equal(theme.mode.value, 'dark');
});
