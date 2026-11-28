import { Component, inject, signal } from '@angular/core';
import { MatIconModule } from '@angular/material/icon';
import { ActivatedRoute, Router } from '@angular/router';
import { AuthStore } from '../../core/auth.store';
import { Rpc } from '../../core/rpc.service';
import { TPipe } from '../../core/i18n';

/** Messages for the `?error=` codes the backend's /auth/google/callback redirects with. */
const ERRORS: Record<string, string> = {
  not_allowed: 'This Google account is not allowed to use this workspace.',
  unverified: 'Your Google account email is not verified.',
  conflict: 'This email is already linked to a different Google account.',
  denied: 'Sign-in was cancelled.',
  state: 'The sign-in session expired. Please try again.',
  exchange: 'Google sign-in failed. Please try again.',
  server: 'Something went wrong on the server. Please try again.',
};

@Component({
  selector: 'app-login',
  imports: [MatIconModule, TPipe],
  styles: `
    .wrap { min-height: 100dvh; display: grid; place-items: center; padding: 16px; box-sizing: border-box; }
    .card { width: 100%; max-width: 400px; padding: 24px; }
    .brand { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; font: 500 18px/24px Roboto, sans-serif; letter-spacing: -.45px; }
    .logo { display: grid; place-items: center; width: 32px; height: 32px; border-radius: 8px; background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); }
    .logo mat-icon { font-size: 20px; width: 20px; height: 20px; }
    h1 { margin: 0; font: 600 24px/32px Roboto, sans-serif; }
    .lead { margin: 8px 0 20px; font: 400 14px/20px Roboto, sans-serif; }
    .google { width: 100%; gap: 12px; }
    .google svg { width: 18px; height: 18px; flex: none; }
    .err { margin: 0 0 16px; padding: 8px 12px; border-radius: 8px; font: 400 13px/18px Roboto, sans-serif;
      background: color-mix(in srgb, var(--mat-sys-error) 10%, transparent); color: var(--mat-sys-error); }
    .note { margin: 16px 0 0; padding-top: 12px; border-top: 1px solid var(--mat-sys-outline-variant); text-align: center; font: 400 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
  `,
  template: `
    <div class="wrap">
      <div class="panel-card card">
        <div class="brand"><span class="logo"><mat-icon>view_kanban</mat-icon></span>Scrum</div>
        <h1>{{ 'Sign in' | t }}</h1>
        <p class="lead muted">{{ 'Continue with your Google account to open your workspace.' | t }}</p>
        @if (message()) { <p class="err" role="alert">{{ message() | t }}</p> }
        @if (enabled() === false) {
          <p class="err" role="alert">{{ 'Google sign-in is not configured on this server.' | t }}</p>
        }
        <button class="btn outline google" type="button" (click)="signIn()" [disabled]="enabled() !== true">
          <svg viewBox="0 0 48 48" aria-hidden="true">
            <path fill="#EA4335" d="M24 9.5c3.5 0 6.6 1.2 9.1 3.6l6.8-6.8C35.8 2.4 30.3 0 24 0 14.6 0 6.5 5.4 2.6 13.2l7.9 6.1C12.4 13.6 17.7 9.5 24 9.5z"/>
            <path fill="#4285F4" d="M46.5 24.5c0-1.6-.1-3.1-.4-4.5H24v9h12.7c-.6 3-2.3 5.5-4.8 7.2l7.6 5.9c4.4-4.1 7-10.1 7-17.6z"/>
            <path fill="#FBBC05" d="M10.5 28.7a14.5 14.5 0 0 1 0-9.4l-7.9-6.1a24 24 0 0 0 0 21.6l7.9-6.1z"/>
            <path fill="#34A853" d="M24 48c6.5 0 11.9-2.1 15.9-5.8l-7.6-5.9c-2.1 1.4-4.9 2.3-8.3 2.3-6.3 0-11.6-4.1-13.5-9.8l-7.9 6.1C6.5 42.6 14.6 48 24 48z"/>
          </svg>
          {{ 'Continue with Google' | t }}</button>
        <p class="note muted">{{ 'Access is limited to approved accounts.' | t }}</p>
      </div>
    </div>
  `,
})
export class Login {
  private readonly rpc = inject(Rpc);
  private readonly auth = inject(AuthStore);
  private readonly router = inject(Router);

  protected readonly enabled = signal<boolean | null>(null);
  protected readonly message = signal('');

  constructor() {
    const code = inject(ActivatedRoute).snapshot.queryParamMap.get('error');
    if (code) {
      // hasOwn: ?error=constructor / toString must not resolve to inherited Object members.
      this.message.set(Object.hasOwn(ERRORS, code) ? ERRORS[code] : ERRORS['server']);
      // Drop the code so a refresh doesn't keep showing a stale error.
      void this.router.navigate([], { queryParams: { error: null }, replaceUrl: true });
    }
    void this.init();
  }

  private async init(): Promise<void> {
    // Fetch the config independently of the session check so a slow/failed restore can't leave the button stuck.
    const config = this.rpc.auth.getAuthConfig({}).then(
      (c) => void this.enabled.set(c.googleOauthEnabled),
      () => {
        // A network/server failure is not "not configured": keep the button usable and say so.
        this.enabled.set(true);
        if (!this.message()) this.message.set(ERRORS['server']); // don't hide the reason from ?error=
      },
    );
    // Already signed in (e.g. opened /login again): go straight to the app.
    await this.auth.restore();
    if (this.auth.loggedIn()) {
      await this.router.navigateByUrl('/board');
      return;
    }
    await config;
  }

  /** Full-page navigation: Google's consent screen cannot run inside an XHR. */
  protected signIn(): void {
    window.location.href = '/auth/google/login';
  }
}
