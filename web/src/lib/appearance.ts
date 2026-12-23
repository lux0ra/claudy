export type ThemeMode = 'system' | 'light' | 'dark';
export type DarkPresetId = 'default' | 'oled';

export interface AppearanceState {
  mode: ThemeMode;
  preset: DarkPresetId;
}

export const THEME_STORAGE_KEY = 'claudy-theme';
export const APPEARANCE_STORAGE_KEY = 'claudy-dark-appearance';
export const APPEARANCE_EVENT = 'claudy-appearance-change';

export const OLED_DARK_PALETTE = {
  bg: '#000000',
  card: '#090909',
  border: '#1B1B1B',
} as const;

export function loadAppearance(): AppearanceState {
  let mode: ThemeMode = 'system';
  let preset: DarkPresetId = 'default';

  if (typeof localStorage === 'undefined') {
    return { mode, preset };
  }

  const rawTheme = localStorage.getItem(THEME_STORAGE_KEY) || localStorage.getItem('luxora-theme');
  if (rawTheme === 'light' || rawTheme === 'dark' || rawTheme === 'system') {
    mode = rawTheme;
  }

  try {
    const raw = localStorage.getItem(APPEARANCE_STORAGE_KEY);
    if (raw === 'oled') {
      preset = 'oled';
    } else if (raw && raw.startsWith('{')) {
      const parsed = JSON.parse(raw);
      if (parsed && parsed.preset === 'oled') preset = 'oled';
    }
  } catch {
    // ignore malformed local preference
  }

  return { mode, preset };
}

const DARK_CSS_VARS = ['--bg', '--card', '--border', '--card-border'] as const;

export function applyAppearance(state: AppearanceState): boolean {
  if (typeof document === 'undefined' || typeof window === 'undefined') return false;
  const prefersDark = window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false;
  const isDark = state.mode === 'dark' || (state.mode === 'system' && prefersDark);
  const root = document.documentElement;
  root.classList.toggle('dark', isDark);

  let themeColor = '#fafafa';
  if (!isDark || state.preset === 'default') {
    delete root.dataset.oled;
    for (const v of DARK_CSS_VARS) {
      root.style.removeProperty(v);
    }
    if (isDark) themeColor = '#030303';
  } else {
    root.dataset.oled = '1';
    root.style.setProperty('--bg', OLED_DARK_PALETTE.bg);
    root.style.setProperty('--card', OLED_DARK_PALETTE.card);
    root.style.setProperty('--border', OLED_DARK_PALETTE.border);
    root.style.setProperty('--card-border', '#161616');
    themeColor = OLED_DARK_PALETTE.bg;
  }

  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', themeColor);
  return isDark;
}

let themeSwitchTimer: ReturnType<typeof setTimeout> | undefined;

function pulseThemeTransition(): void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return;
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return;
  const root = document.documentElement;
  root.classList.add('theme-switching');
  clearTimeout(themeSwitchTimer);
  themeSwitchTimer = setTimeout(() => {
    root.classList.remove('theme-switching');
  }, 210);
}

export function saveAppearance(state: AppearanceState): boolean {
  pulseThemeTransition();
  if (typeof localStorage !== 'undefined') {
    if (state.mode === 'system') {
      localStorage.removeItem(THEME_STORAGE_KEY);
    } else {
      localStorage.setItem(THEME_STORAGE_KEY, state.mode);
    }
    if (state.preset === 'oled') {
      localStorage.setItem(APPEARANCE_STORAGE_KEY, 'oled');
    } else {
      localStorage.removeItem(APPEARANCE_STORAGE_KEY);
    }
  }
  const isDark = applyAppearance(state);
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(APPEARANCE_EVENT, { detail: state }));
  }
  return isDark;
}

export function setThemeMode(mode: ThemeMode): boolean {
  const cur = loadAppearance();
  return saveAppearance({ ...cur, mode });
}

export function resetAppearance(): AppearanceState {
  const def: AppearanceState = { mode: 'system', preset: 'default' };
  saveAppearance(def);
  return def;
}

let mediaBound = false;
export function ensureSystemThemeSync(): void {
  if (mediaBound || typeof window === 'undefined' || !window.matchMedia) return;
  mediaBound = true;
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const onChange = () => {
    const cur = loadAppearance();
    if (cur.mode === 'system') {
      applyAppearance(cur);
      window.dispatchEvent(new CustomEvent(APPEARANCE_EVENT, { detail: cur }));
    }
  };
  mq.addEventListener?.('change', onChange);
}
