import { Injectable, effect, signal } from '@angular/core';

export type ThemeMode = 'system' | 'light' | 'dark';
const KEY = 'jira.theme';

@Injectable({ providedIn: 'root' })
export class ThemeService {
  readonly mode = signal<ThemeMode>(this.load());

  constructor() {
    effect(() => {
      const m = this.mode();
      const root = document.documentElement;
      if (m === 'system') root.removeAttribute('data-theme');
      else root.setAttribute('data-theme', m);
      try {
        localStorage.setItem(KEY, m);
      } catch {
        /* storage may be unavailable (private mode); the theme just won't persist */
      }
    });
  }

  cycle(): void {
    const order: ThemeMode[] = ['system', 'light', 'dark'];
    this.mode.set(order[(order.indexOf(this.mode()) + 1) % order.length]);
  }

  private load(): ThemeMode {
    try {
      const v = localStorage.getItem(KEY);
      if (v === 'light' || v === 'dark') return v;
    } catch {
      /* ignore */
    }
    return 'system';
  }
}
