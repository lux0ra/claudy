export type Locale = 'en' | 'ru';
export type LocalePreference = 'system' | Locale;

export const SUPPORTED_LOCALES: readonly Locale[] = ['en', 'ru'];
export const DEFAULT_LOCALE: Locale = 'en';
export const LOCALE_STORAGE_KEY = 'claudy-locale';

export type TranslationDict = Record<string, string>;
export type TranslationVars = Record<string, string | number>;

const pluralRulesCache = new Map<string, Intl.PluralRules>();
const dateFmtCache = new Map<string, Intl.DateTimeFormat>();
const numFmtCache = new Map<string, Intl.NumberFormat>();

function getPluralRules(locale: Locale): Intl.PluralRules {
  let pr = pluralRulesCache.get(locale);
  if (!pr) {
    pr = new Intl.PluralRules(locale);
    pluralRulesCache.set(locale, pr);
  }
  return pr;
}

export function normalizeLocale(raw?: string | null): Locale | null {
  if (!raw) return null;
  const low = raw.trim().toLowerCase();
  if (low === 'en' || low.startsWith('en-')) return 'en';
  if (low === 'ru' || low.startsWith('ru-')) return 'ru';
  return null;
}

export function detectBrowserLocale(langs?: readonly string[]): Locale {
  const candidates =
    langs ??
    (typeof navigator !== 'undefined'
      ? navigator.languages?.length
        ? navigator.languages
        : [navigator.language]
      : []);
  for (const raw of candidates) {
    const matched = normalizeLocale(raw);
    if (matched) return matched;
  }
  return DEFAULT_LOCALE;
}

export function resolveLocale(pref: LocalePreference, browserLangs?: readonly string[]): Locale {
  if (pref === 'en' || pref === 'ru') return pref;
  return detectBrowserLocale(browserLangs);
}

export function interpolate(template: string, vars?: TranslationVars): string {
  if (!vars) return template;
  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (match, key) => {
    const val = vars[key];
    return val === undefined || val === null ? match : String(val);
  });
}

export function lookupTranslation(
  primary: TranslationDict,
  fallback: TranslationDict,
  key: string,
  vars?: TranslationVars
): string {
  const tpl = primary[key] ?? fallback[key] ?? key;
  return interpolate(tpl, vars);
}

export function lookupPlural(
  locale: Locale,
  primary: TranslationDict,
  fallback: TranslationDict,
  baseKey: string,
  count: number,
  vars?: TranslationVars
): string {
  const cat = getPluralRules(locale).select(count);
  const fullKey = `${baseKey}.${cat}`;
  const otherKey = `${baseKey}.other`;
  const merged: TranslationVars = { count: formatNumberLocalized(count, locale), ...vars };
  const tpl =
    primary[fullKey] ??
    primary[otherKey] ??
    fallback[fullKey] ??
    fallback[otherKey] ??
    baseKey;
  return interpolate(tpl, merged);
}

export function formatNumberLocalized(n: number, locale: Locale): string {
  const key = locale;
  let fmt = numFmtCache.get(key);
  if (!fmt) {
    fmt = new Intl.NumberFormat(locale);
    numFmtCache.set(key, fmt);
  }
  return fmt.format(n);
}

export function formatBytesLocalized(bytes: number, locale: Locale): string {
  const units = locale === 'ru' ? ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'] : ['B', 'KB', 'MB', 'GB', 'TB'];
  if (!bytes || bytes <= 0) return `0 ${units[0]}`;
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, i);
  const digits = val >= 10 || i === 0 ? 0 : 1;
  const formatted = new Intl.NumberFormat(locale, {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(val);
  return `${formatted} ${units[i]}`;
}

export function formatDateLocalized(iso: string, locale: Locale): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const key = `${locale}:full`;
  let fmt = dateFmtCache.get(key);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(locale, {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    });
    dateFmtCache.set(key, fmt);
  }
  return fmt.format(d);
}

export function formatTimeLocalized(date: Date, locale: Locale): string {
  const key = `${locale}:time`;
  let fmt = dateFmtCache.get(key);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit' });
    dateFmtCache.set(key, fmt);
  }
  return fmt.format(date);
}

export function formatDateHourLocalized(date: Date, locale: Locale): string {
  const key = `${locale}:datehour`;
  let fmt = dateFmtCache.get(key);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', hour: '2-digit' });
    dateFmtCache.set(key, fmt);
  }
  return fmt.format(date);
}

export function formatDateTimeLocaleString(date: Date, locale: Locale): string {
  const key = `${locale}:dtfull`;
  let fmt = dateFmtCache.get(key);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(locale, { dateStyle: 'short', timeStyle: 'short' });
    dateFmtCache.set(key, fmt);
  }
  return fmt.format(date);
}

export function formatETALocalized(sec: number, locale: Locale): string {
  if (!sec || sec <= 0 || !Number.isFinite(sec)) return '';
  if (sec < 60) {
    const s = Math.ceil(sec);
    return locale === 'ru' ? `${s} с` : `${s}s`;
  }
  const m = Math.floor(sec / 60);
  const s = Math.ceil(sec % 60);
  return locale === 'ru' ? `${m} мин ${s} с` : `${m}m ${s}s`;
}

export function formatUptimeLocalized(sec: number, locale: Locale): string {
  if (!sec || sec < 60) return locale === 'ru' ? `${sec || 0} с` : `${sec || 0}s`;
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return locale === 'ru' ? `${d} д ${h} ч` : `${d}d ${h}h`;
  if (h > 0) return locale === 'ru' ? `${h} ч ${m} мин` : `${h}h ${m}m`;
  return locale === 'ru' ? `${m} мин` : `${m}m`;
}
