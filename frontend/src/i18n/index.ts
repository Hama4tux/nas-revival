import { cs } from './cs';
import { en } from './en';

/** Shape of a language dictionary; Czech is the reference, other languages must match it. */
export type Dict = typeof cs;
export type Lang = 'cs' | 'en';

export const LANGS: Lang[] = ['cs', 'en'];
const KEY = 'nr-lang';

function stored(): Lang | null {
  try {
    const v = localStorage.getItem(KEY);
    if (v === 'cs' || v === 'en') return v;
  } catch { /* storage unavailable */ }
  return null;
}

/**
 * The saved choice, else the browser language (Czech and Slovak get Czech), else English.
 * Outside a browser (unit tests) the reference language is Czech.
 */
export function detectLang(): Lang {
  if (typeof document === 'undefined') return 'cs';
  const saved = stored();
  if (saved) return saved;
  const prefs = navigator.languages?.length ? navigator.languages : [navigator.language];
  for (const p of prefs) {
    const base = (p ?? '').toLowerCase().split('-')[0];
    if (base === 'cs' || base === 'sk') return 'cs';
    if (base === 'en') return 'en';
  }
  return 'en';
}

/** Chosen once at start-up: dictionaries are read at module level, so a switch reloads the page. */
export const lang: Lang = detectLang();
export const tr: Dict = lang === 'en' ? en : cs;
/** Locale for numbers and dates; English uses day-first dates and a 24-hour clock. */
export const locale = lang === 'en' ? 'en-GB' : 'cs-CZ';

export function setLang(next: Lang): void {
  if (next === lang) return;
  try { localStorage.setItem(KEY, next); } catch { return; /* storage unavailable: the browser language stays */ }
  location.reload();
}

export function initLang(): void {
  document.documentElement.lang = lang;
}
