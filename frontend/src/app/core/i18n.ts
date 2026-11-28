import { Injectable, Pipe, PipeTransform, effect, inject, signal } from '@angular/core';
import { JA } from './i18n.ja';

export type Lang = 'en' | 'ja';
const KEY = 'jira.lang';

export type Params = Record<string, string | number>;

/**
 * Tiny runtime i18n. The English source text is the key, so templates read naturally
 * (`{{ 'Create issue' | t }}`) and a missing translation falls back to English.
 * Placeholders use `{name}`.
 */
@Injectable({ providedIn: 'root' })
export class I18n {
  readonly lang = signal<Lang>(this.initial());

  constructor() {
    effect(() => {
      const l = this.lang();
      document.documentElement.lang = l;
      try {
        localStorage.setItem(KEY, l);
      } catch {
        /* storage may be unavailable; the choice just won't persist */
      }
    });
  }

  /** BCP-47 locale for Intl / date formatting. */
  locale(): string {
    return this.lang() === 'ja' ? 'ja-JP' : 'en-US';
  }

  t(key: string, params?: Params): string {
    const text = this.lang() === 'ja' ? (JA[key] ?? key) : key;
    return params ? text.replace(/\{(\w+)\}/g, (_, k: string) => String(params[k] ?? '')) : text;
  }

  /** Localised "Nov 24" style date from a YYYY-MM-DD or ISO string. */
  shortDate(value: string, withTime = false): string {
    const d = new Date(/^\d{4}-\d{2}-\d{2}$/.test(value) ? `${value}T00:00:00` : value);
    if (isNaN(d.getTime())) return value;
    const opts: Intl.DateTimeFormatOptions = withTime
      ? { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false }
      : { month: 'short', day: 'numeric' };
    return d.toLocaleDateString(this.locale(), opts);
  }

  /** "2 hours ago" / "2時間前"; older than a week falls back to a short date. */
  ago(iso: string): string {
    const ms = Date.now() - Date.parse(iso);
    if (isNaN(ms)) return '';
    const mins = Math.floor(ms / 60000);
    if (mins < 1) return this.t('just now');
    if (mins < 60) return this.t(mins === 1 ? '{n} minute ago' : '{n} minutes ago', { n: mins });
    if (mins < 1440) return this.t(mins < 120 ? '{n} hour ago' : '{n} hours ago', { n: Math.floor(mins / 60) });
    if (mins < 10080) return this.t(mins < 2880 ? '{n} day ago' : '{n} days ago', { n: Math.floor(mins / 1440) });
    return this.shortDate(iso);
  }

  private initial(): Lang {
    try {
      const saved = localStorage.getItem(KEY);
      if (saved === 'en' || saved === 'ja') return saved;
    } catch {
      /* ignore */
    }
    return typeof navigator !== 'undefined' && navigator.language?.toLowerCase().startsWith('ja') ? 'ja' : 'en';
  }
}

/** `{{ 'Create issue' | t }}` or `{{ 'Add to {name}' | t: { name: x } }}`. Impure so it follows the language signal. */
@Pipe({ name: 't', pure: false })
export class TPipe implements PipeTransform {
  private readonly i18n = inject(I18n);
  transform(key: string, params?: Params): string {
    return this.i18n.t(key, params);
  }
}
