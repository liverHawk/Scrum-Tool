import { Component, computed, inject, signal } from '@angular/core';
import { MatIconModule } from '@angular/material/icon';
import { MatMenuModule } from '@angular/material/menu';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRouteSnapshot, NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { filter, map } from 'rxjs';
import { AuthStore } from '../../core/auth.store';
import { ProjectStore } from '../../core/project.store';
import { I18n, Lang, TPipe } from '../../core/i18n';
import { ThemeMode, ThemeService } from '../../core/theme.service';

const NAV = [
  { path: 'board', label: 'Board', icon: 'view_kanban' },
  { path: 'backlog', label: 'Backlog', icon: 'list_alt' },
  { path: 'roadmap', label: 'Roadmap', icon: 'timeline' },
  { path: 'reports', label: 'Reports', icon: 'insights' },
  { path: 'retro', label: 'Retrospective', icon: 'forum' },
  { path: 'guide', label: 'Scrum guide', icon: 'school' },
  { path: 'settings', label: 'Settings', icon: 'settings' },
];

const LANGS: { code: Lang; label: string }[] = [
  { code: 'en', label: 'EN' },
  { code: 'ja', label: '日本語' },
];

const THEMES: { mode: ThemeMode; label: string; icon: string }[] = [
  { mode: 'light', label: 'Light', icon: 'light_mode' },
  { mode: 'dark', label: 'Dark', icon: 'dark_mode' },
  { mode: 'system', label: 'Auto', icon: 'brightness_auto' },
];

@Component({
  selector: 'app-shell',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, MatIconModule, MatMenuModule, TPipe],
  styles: `
    :host { display: flex; flex-direction: column; height: 100dvh; }
    mat-icon { font-size: 20px; width: 20px; height: 20px; }
    button { font-family: inherit; color: inherit; border: 0; background: none; cursor: pointer; }

    header { display: flex; align-items: center; gap: 12px; height: 56px; flex: none; box-sizing: border-box; padding: 0 16px;
      background: var(--mat-sys-surface-container-low); border-bottom: 1px solid var(--mat-sys-outline-variant); }
    .icon-btn { display: grid; place-items: center; width: 36px; height: 36px; border-radius: 8px; }
    .icon-btn:hover, .project:hover, .user:hover { background: var(--mat-sys-surface-container); }
    .brand { display: flex; align-items: center; gap: 8px; padding-right: 8px; font: 500 18px/24px Roboto, sans-serif; letter-spacing: -.45px; }
    .logo { display: grid; place-items: center; width: 28px; height: 28px; border-radius: 8px; background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); }
    .logo mat-icon { font-size: 18px; width: 18px; height: 18px; }
    .divider { width: 1px; height: 20px; background: var(--mat-sys-outline-variant); }
    .project, .user { display: flex; align-items: center; gap: 8px; padding: 6px 10px; border-radius: 8px; font: 500 14px/20px Roboto, sans-serif; letter-spacing: .1px; }
    .project .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--mat-sys-primary); }
    .project mat-icon, .user mat-icon { font-size: 18px; width: 18px; height: 18px; }
    .spacer { flex: 1; }

    .themes + .themes { margin-left: -4px; }
    .themes { display: flex; padding: 3px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container); }
    .themes button { display: flex; align-items: center; gap: 4px; padding: 4px 8px; border-radius: 6px; color: var(--mat-sys-on-surface-variant); font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .themes button mat-icon { font-size: 16px; width: 16px; height: 16px; }
    .themes button.on { background: var(--mat-sys-surface-container-lowest); color: var(--mat-sys-on-surface); }
    .user .avatar { width: 28px; height: 28px; background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); font-size: 12px; }

    .body { display: flex; flex: 1; min-height: 0; }
    nav { flex: none; width: 232px; box-sizing: border-box; padding: 12px; overflow-y: auto;
      background: var(--mat-sys-surface-container-low); border-right: 1px solid var(--mat-sys-outline-variant); }
    nav[hidden] { display: none; }
    nav a { display: flex; align-items: center; gap: 12px; height: 40px; padding: 0 12px; margin-bottom: 4px; border-radius: 8px;
      color: var(--mat-sys-on-surface); text-decoration: none; font: 500 14px/20px Roboto, sans-serif; letter-spacing: .1px; }
    nav a:hover { background: var(--mat-sys-surface-container); }
    nav a.active { background: var(--mat-sys-secondary-container); color: var(--mat-sys-on-secondary-container); }
    main { flex: 1; min-width: 0; overflow: auto; }
    @media (max-width: 899px) {
      nav { position: absolute; z-index: 5; top: 56px; bottom: 0; box-shadow: var(--mat-sys-level2); }
    }
  `,
  template: `
    <header>
      <button class="icon-btn" (click)="nav.set(!nav())" [attr.aria-label]="'Toggle navigation' | t"><mat-icon>menu</mat-icon></button>
      <div class="brand"><span class="logo"><mat-icon>view_kanban</mat-icon></span>Scrum</div>
      <span class="divider"></span>
      @if (projects.projects().length) {
        <button class="project" [matMenuTriggerFor]="projectMenu" [attr.aria-label]="'Project' | t">
          <span class="dot"></span>{{ projects.current()?.key }} · {{ projects.current()?.name }}<mat-icon>expand_more</mat-icon>
        </button>
        <mat-menu #projectMenu="matMenu">
          @for (p of projects.projects(); track p.id) {
            <button mat-menu-item (click)="projects.select(p.id)">{{ p.key }} · {{ p.name }}</button>
          }
        </mat-menu>
      }
      <span class="spacer"></span>
      <div class="themes" role="group" [attr.aria-label]="'Language' | t">
        @for (l of langs; track l.code) {
          <button [class.on]="i18n.lang() === l.code" [attr.aria-pressed]="i18n.lang() === l.code" [attr.lang]="l.code" (click)="i18n.lang.set(l.code)">{{ l.label }}</button>
        }
      </div>
      <div class="themes" role="group" [attr.aria-label]="'Theme' | t">
        @for (t of themes; track t.mode) {
          <button [class.on]="theme.mode() === t.mode" [attr.aria-pressed]="theme.mode() === t.mode" (click)="theme.mode.set(t.mode)">
            <mat-icon>{{ t.icon }}</mat-icon>{{ t.label | t }}
          </button>
        }
      </div>
      <button class="user" [matMenuTriggerFor]="userMenu">
        <span class="avatar">{{ initials() }}</span>{{ auth.user()?.name }}<mat-icon>expand_more</mat-icon>
      </button>
      <mat-menu #userMenu="matMenu"><button mat-menu-item (click)="auth.logout()">{{ 'Sign out' | t }}</button></mat-menu>
    </header>
    <div class="body">
      <nav [hidden]="!nav()" [attr.aria-label]="'Project navigation' | t">
        @for (n of items; track n.path) {
          <a [routerLink]="n.path" routerLinkActive="active"><mat-icon>{{ n.icon }}</mat-icon>{{ n.label | t }}</a>
        }
      </nav>
      <main>
        @if (projects.current() || (projectFree() && projects.ready())) { <router-outlet /> }
        @else if (projects.ready() && !projects.loading()) {
          <div class="page"><p class="muted">{{ 'No projects yet. Create one under Settings.' | t }}</p></div>
        }
      </main>
    </div>
  `,
})
export class Shell {
  protected readonly auth = inject(AuthStore);
  protected readonly projects = inject(ProjectStore);
  protected readonly theme = inject(ThemeService);
  protected readonly items = NAV;
  protected readonly themes = THEMES;
  protected readonly langs = LANGS;
  protected readonly i18n = inject(I18n);
  protected readonly nav = signal(window.innerWidth >= 900);
  private readonly router = inject(Router);
  /** Routes marked `data.projectFree` (Settings, Guide) render before the first project exists. */
  protected readonly projectFree = toSignal(
    this.router.events.pipe(filter((e) => e instanceof NavigationEnd), map(() => this.isProjectFree())),
    { initialValue: this.isProjectFree() },
  );
  protected readonly initials = computed(() =>
    (this.auth.user()?.name ?? '').split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join(''),
  );

  private isProjectFree(): boolean {
    let r: ActivatedRouteSnapshot | null = this.router.routerState.snapshot.root;
    while (r) {
      if (r.data['projectFree']) return true;
      r = r.firstChild;
    }
    return false;
  }
}
