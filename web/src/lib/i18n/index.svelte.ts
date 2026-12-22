import {
  DEFAULT_LOCALE,
  LOCALE_STORAGE_KEY,
  formatBytesLocalized,
  formatDateHourLocalized,
  formatDateLocalized,
  formatDateTimeLocaleString,
  formatETALocalized,
  formatNumberLocalized,
  formatTimeLocalized,
  formatUptimeLocalized,
  lookupPlural,
  lookupTranslation,
  resolveLocale,
  type Locale,
  type LocalePreference,
  type TranslationDict,
  type TranslationVars,
} from './core';
import { en } from './en';

export type { Locale, LocalePreference, TranslationVars };
export type TranslationKey = keyof typeof en;

const loadedDicts: Partial<Record<Locale, TranslationDict>> = { en };
const inflightLoads: Partial<Record<Locale, Promise<TranslationDict>>> = {};

function readStoredPreference(): LocalePreference {
  if (typeof localStorage === 'undefined') return 'system';
  try {
    const raw = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (raw === 'en' || raw === 'ru' || raw === 'system') return raw;
  } catch {
    // ignore storage errors
  }
  return 'system';
}

let preferenceState = $state<LocalePreference>(readStoredPreference());
let localeState = $state<Locale>(resolveLocale(preferenceState));
let dictVersion = $state(0);

function syncDocumentLang(locale: Locale) {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale;
  }
}

async function ensureDictLoaded(locale: Locale): Promise<TranslationDict> {
  if (loadedDicts[locale]) return loadedDicts[locale]!;
  if (locale === 'ru') {
    if (!inflightLoads.ru) {
      inflightLoads.ru = import('./ru').then((mod) => {
        loadedDicts.ru = mod.ru;
        dictVersion++;
        return mod.ru;
      });
    }
    return inflightLoads.ru;
  }
  return en;
}

export async function initI18n(): Promise<Locale> {
  const pref = readStoredPreference();
  preferenceState = pref;
  const target = resolveLocale(pref);
  if (target !== 'en') {
    await ensureDictLoaded(target);
  }
  localeState = target;
  syncDocumentLang(target);
  return target;
}

export async function setLocalePreference(pref: LocalePreference): Promise<Locale> {
  preferenceState = pref;
  if (typeof localStorage !== 'undefined') {
    try {
      if (pref === 'system') {
        localStorage.removeItem(LOCALE_STORAGE_KEY);
      } else {
        localStorage.setItem(LOCALE_STORAGE_KEY, pref);
      }
    } catch {
      // ignore storage errors
    }
  }
  const target = resolveLocale(pref);
  if (target !== 'en') {
    await ensureDictLoaded(target);
  }
  localeState = target;
  dictVersion++;
  syncDocumentLang(target);
  return target;
}

export const i18n = {
  get locale(): Locale {
    return localeState;
  },
  get preference(): LocalePreference {
    return preferenceState;
  },
  get ready(): boolean {
    return Boolean(loadedDicts[localeState]);
  },
};

export function t(key: TranslationKey | (string & {}), vars?: TranslationVars): string {
  // Touch reactive state so Svelte 5 re-renders automatically on locale switch.
  void dictVersion;
  const cur = localeState;
  const primary = loadedDicts[cur] ?? en;
  return lookupTranslation(primary, en, key, vars);
}

export function tp(baseKey: string, count: number, vars?: TranslationVars): string {
  void dictVersion;
  const cur = localeState;
  const primary = loadedDicts[cur] ?? en;
  return lookupPlural(cur, primary, en, baseKey, count, vars);
}

export function formatBytes(bytes: number): string {
  void dictVersion;
  return formatBytesLocalized(bytes, localeState);
}

export function formatNumber(n: number): string {
  void dictVersion;
  return formatNumberLocalized(n, localeState);
}

export function formatDate(iso: string): string {
  void dictVersion;
  return formatDateLocalized(iso, localeState);
}

export function formatTime(date: Date): string {
  void dictVersion;
  return formatTimeLocalized(date, localeState);
}

export function formatDateHour(date: Date): string {
  void dictVersion;
  return formatDateHourLocalized(date, localeState);
}

export function formatDateTime(date: Date): string {
  void dictVersion;
  return formatDateTimeLocaleString(date, localeState);
}

export function formatETA(sec: number): string {
  void dictVersion;
  return formatETALocalized(sec, localeState);
}

export function formatUptime(sec: number): string {
  void dictVersion;
  return formatUptimeLocalized(sec, localeState);
}

export function formatSpeed(bps: number): string {
  void dictVersion;
  if (!bps || bps <= 0) return '';
  return `${formatBytesLocalized(bps, localeState)}/${localeState === 'ru' ? 'с' : 's'}`;
}

export function formatRetention(expiresAt?: string, pinned?: boolean): string {
  void dictVersion;
  if (pinned) return t('time.pinned');
  if (!expiresAt) return t('time.neverExpires');
  const diff = new Date(expiresAt).getTime() - Date.now();
  if (diff <= 0) return t('time.expiringSoon');
  const hours = Math.floor(diff / 3600000);
  if (hours < 24) return t('time.hoursLeft', { count: hours });
  const days = Math.ceil(hours / 24);
  return t('time.daysLeft', { count: days });
}

export function translateError(err: unknown, fallbackKey: TranslationKey = 'error.generic'): string {
  void dictVersion;
  if (err && typeof err === 'object' && 'code' in err && typeof (err as { code?: unknown }).code === 'string') {
    const code = (err as { code: string }).code;
    const mappedKey = `err.${code}`;
    if (mappedKey in en) {
      return t(mappedKey);
    }
  }
  if (err instanceof Error && err.message) {
    // Only return raw server message in English; in Russian prefer a safe localized fallback if untranslated.
    if (localeState === DEFAULT_LOCALE) return err.message;
    const low = err.message.toLowerCase();
    if (low.includes('unauthorized')) return t('err.auth.unauthorized');
    if (low.includes('forbidden')) return t('err.auth.forbidden');
    if (low.includes('not found')) return t('err.common.not_found');
    if (low.includes('rate limit') || low.includes('too many')) return t('err.common.rate_limited');
    if (low.includes('quota')) return t('err.upload.quota_exceeded');
    if (low.includes('password')) return t('err.auth.invalid_credentials');
    if (low.includes('clipboard')) return t('common.clipboardUnavailable');
    if (low.includes('network') || low.includes('failed to fetch')) return t('error.network');
  }
  return t(fallbackKey);
}
