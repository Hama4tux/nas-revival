import { describe, expect, it } from 'vitest';
import { cs } from './cs';
import { en } from './en';
import { detectLang } from '.';

/** Keys of nested objects, so a Record<string, string> map cannot silently miss an entry. */
function keys(o: unknown, prefix = ''): string[] {
  if (o == null || typeof o !== 'object' || Array.isArray(o)) return [prefix];
  return Object.entries(o).flatMap(([k, v]) => keys(v, prefix ? `${prefix}.${k}` : k)).sort();
}

describe('dictionaries', () => {
  it('English has exactly the Czech keys', () => {
    expect(keys(en)).toEqual(keys(cs));
  });

  it('arrays have the same length', () => {
    const walk = (a: unknown, b: unknown, path: string) => {
      if (Array.isArray(a)) { expect(Array.isArray(b), path).toBe(true); expect((b as unknown[]).length, path).toBe(a.length); return; }
      if (a && typeof a === 'object') for (const k of Object.keys(a)) walk((a as never)[k], (b as never)[k], `${path}.${k}`);
    };
    walk(cs, en, 'cs');
  });

  it('English texts contain no Czech letters (except the switch back to Czech)', () => {
    const czech = /[áčďéěíňóřšťúůýž]/i;
    const bad: string[] = [];
    const walk = (v: unknown, path: string) => {
      if (typeof v === 'string') { if (czech.test(v) && path !== 'language.switchTo') bad.push(path); return; }
      if (typeof v === 'function') { const s = String(v); if (czech.test(s)) bad.push(path); return; }
      if (v && typeof v === 'object') for (const [k, x] of Object.entries(v)) walk(x, path ? `${path}.${k}` : k);
    };
    walk(en, '');
    expect(bad).toEqual([]);
  });

  it('falls back to Czech outside a browser', () => {
    expect(detectLang()).toBe('cs');
  });
});
