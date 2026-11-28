import { Injectable, computed, inject, signal } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { User } from '../../gen/jira/v1/jira_pb';
import { Rpc } from './rpc.service';

@Injectable({ providedIn: 'root' })
export class AuthStore {
  private readonly rpc = inject(Rpc);
  private readonly router = inject(Router);

  readonly user = signal<User | null>(null);
  readonly loggedIn = computed(() => this.user() !== null);
  private restored: Promise<void> | null = null;

  /** Restores the session from the cookie once; later calls reuse the result. */
  restore(): Promise<void> {
    this.restored ??= this.rpc.auth.getMe({}).then(
      (r) => void this.user.set(r.user ?? null),
      () => void this.user.set(null),
    );
    return this.restored;
  }

  async login(email: string, password: string): Promise<void> {
    this.user.set((await this.rpc.auth.login({ email, password })).user ?? null);
  }

  async register(name: string, email: string, password: string): Promise<void> {
    this.user.set((await this.rpc.auth.register({ name, email, password })).user ?? null);
  }

  async logout(): Promise<void> {
    try {
      await this.rpc.auth.logout({});
    } finally {
      this.user.set(null);
      this.restored = null;
      await this.router.navigateByUrl('/login');
    }
  }
}

export const authGuard: CanActivateFn = async () => {
  // inject() only works synchronously, so grab everything before the first await.
  const auth = inject(AuthStore);
  const router = inject(Router);
  await auth.restore();
  return auth.loggedIn() || router.createUrlTree(['/login']);
};
