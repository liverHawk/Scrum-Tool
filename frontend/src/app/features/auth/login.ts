import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { Router } from '@angular/router';
import { AuthStore } from '../../core/auth.store';
import { errorMessage } from '../../core/rpc.service';

@Component({
  selector: 'app-login',
  imports: [FormsModule, MatIconModule],
  styles: `
    .wrap { min-height: 100dvh; display: grid; place-items: center; padding: 16px; box-sizing: border-box; }
    .card { width: 100%; max-width: 400px; padding: 24px; }
    .brand { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; font: 500 18px/24px Roboto, sans-serif; letter-spacing: -.45px; }
    .logo { display: grid; place-items: center; width: 32px; height: 32px; border-radius: 8px; background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); }
    .logo mat-icon { font-size: 20px; width: 20px; height: 20px; }
    h1 { margin: 0; font: 600 24px/32px Roboto, sans-serif; }
    .lead { margin: 8px 0 20px; font: 400 14px/20px Roboto, sans-serif; }
    .fld { margin-bottom: 14px; }
    .hint { margin: 6px 0 0; font: 400 12px/16px Roboto, sans-serif; }
    .go { width: 100%; margin-top: 6px; }
    .demo { margin: 16px 0 12px; padding: 8px 12px; background: var(--mat-sys-surface-container-low); font: 400 12px/16px Roboto, sans-serif; letter-spacing: .2px; color: var(--mat-sys-on-surface-variant); }
    .alt { display: block; width: 100%; margin-top: 16px; padding: 8px 0 0; border: 0; border-top: 1px solid var(--mat-sys-outline-variant); background: none;
      color: var(--mat-sys-on-primary-container); cursor: pointer; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .alt:hover { text-decoration: underline; }
  `,
  template: `
    <div class="wrap">
      <div class="panel-card card">
        <div class="brand"><span class="logo"><mat-icon>view_kanban</mat-icon></span>Scrum</div>
        <h1>{{ registering() ? 'Create account' : 'Sign in' }}</h1>
        <p class="lead muted">{{ registering() ? 'Set up your personal Scrum workspace.' : 'Enter your workspace credentials to continue.' }}</p>
        <form (ngSubmit)="submit()" #f="ngForm">
          @if (registering()) {
            <div class="fld"><label class="flabel" for="l-name">Name</label>
              <input id="l-name" class="input" name="name" placeholder="Alex Rivera" [(ngModel)]="name" autocomplete="name" /></div>
          }
          <div class="fld"><label class="flabel" for="l-email">Email</label>
            <input id="l-email" class="input" type="email" name="email" [placeholder]="registering() ? 'alex@example.com' : 'demo@example.com'" [(ngModel)]="email" required autocomplete="email" /></div>
          <div class="fld"><label class="flabel" for="l-pw">Password</label>
            <input id="l-pw" class="input" type="password" name="password" [placeholder]="registering() ? 'Create a password' : 'Password'" [(ngModel)]="password" required minlength="8"
                   [autocomplete]="registering() ? 'new-password' : 'current-password'" />
            @if (registering()) { <p class="hint muted">At least 8 characters</p> }
          </div>
          @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
          <button class="btn go" type="submit" [disabled]="busy() || f.invalid">{{ registering() ? 'Create account' : 'Sign in' }}</button>
        </form>
        @if (!registering()) { <p class="box demo">Demo: demo&#64;example.com / password123</p> }
        <button class="alt" type="button" (click)="registering.set(!registering()); error.set('')">
          {{ registering() ? 'Already have an account? Sign in' : 'Create an account' }}
        </button>
      </div>
    </div>
  `,
})
export class Login {
  private readonly auth = inject(AuthStore);
  private readonly router = inject(Router);

  protected name = '';
  protected email = '';
  protected password = '';
  protected readonly registering = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    try {
      if (this.registering()) await this.auth.register(this.name, this.email, this.password);
      else await this.auth.login(this.email, this.password);
      await this.router.navigateByUrl('/board');
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.busy.set(false);
    }
  }
}
