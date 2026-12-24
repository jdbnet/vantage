import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { api, type VaultState } from '../core/api';
import { AppStore } from '../state/app.store';
import { errorMessage } from '../ui/errors';
import { Logo } from '../ui/logo';
import { VaultSwitcher } from './vault-switcher';

@Component({
  selector: 'app-login',
  imports: [
    FormField,
    HlmButtonImports,
    HlmFieldImports,
    HlmInputImports,
    HlmSpinnerImports,
    Logo,
    VaultSwitcher,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'bg-background grid min-h-dvh lg:grid-cols-2' },
  template: `
    <div class="flex flex-col gap-4 p-6 md:p-10">
      <div class="flex items-center gap-2 font-medium">
        <app-logo class="size-7" />
        Vantage
      </div>
      <main class="flex flex-1 items-center justify-center">
        <div class="grid w-full max-w-sm gap-6">
          <div class="grid gap-1.5 text-center">
            <h1 class="text-2xl font-semibold tracking-tight">{{ app.needsSetup() ? 'Create your account' : 'Welcome back' }}</h1>
            <p class="text-muted-foreground text-sm text-balance">
              {{ app.needsSetup() ? 'Create the operator account for this node.' : 'Sign in to manage connections and open sessions.' }}
            </p>
          </div>
          <form class="grid gap-4" (submit)="save($event)">
            <div hlmField>
              <label hlmFieldLabel for="username">Username</label>
              <input hlmInput id="username" autocomplete="username" autofocus [formField]="loginForm.username" />
            </div>
            <div hlmField>
              <label hlmFieldLabel for="password">Password</label>
              <input
                hlmInput
                id="password"
                type="password"
                [attr.autocomplete]="app.needsSetup() ? 'new-password' : 'current-password'"
                [formField]="loginForm.password"
              />
            </div>
            @if (error()) {
              <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
            }
            <button hlmBtn type="submit" [disabled]="busy() || loginForm().invalid()">
              @if (busy()) {
                <hlm-spinner />
              }
              {{ app.needsSetup() ? 'Create account' : 'Sign in' }}
            </button>
          </form>
          @if (app.desktop()) {
            <app-vault-switcher (switched)="switched($event)" />
          }
        </div>
      </main>
    </div>
    <aside class="bg-card relative hidden items-center justify-center overflow-hidden border-s p-10 lg:flex" aria-hidden="true">
      <div class="grid w-full max-w-md gap-8">
        <div class="bg-background overflow-hidden rounded-xl border font-mono text-xs">
          <div class="flex items-center gap-2 border-b px-4 py-2.5">
            <span class="bg-success size-1.5 rounded-full"></span>
            <span class="font-sans text-sm font-medium">web-01</span>
            <span class="text-muted-foreground ms-auto font-sans">SSH</span>
          </div>
          <div class="grid gap-1.5 p-4">
            <p><span class="text-primary">deploy&#64;web-01</span>:~$ uptime</p>
            <p class="text-muted-foreground">14:02:11 up 41 days, load average: 0.12</p>
            <p><span class="text-primary">deploy&#64;web-01</span>:~$ df -h /</p>
            <p class="text-muted-foreground">/dev/sda1&nbsp;&nbsp;80G&nbsp;&nbsp;31G&nbsp;&nbsp;46G&nbsp;&nbsp;41% /</p>
            <p><span class="text-primary">deploy&#64;web-01</span>:~$ <span class="bg-primary inline-block h-3.5 w-1.5 align-middle"></span></p>
          </div>
        </div>
        <div class="grid gap-2">
          <p class="text-xl font-semibold tracking-tight">Every machine, one window.</p>
          <p class="text-muted-foreground text-sm">SSH, VNC and RDP sessions with a file manager for your servers and storage.</p>
        </div>
      </div>
    </aside>
  `,
})
export class Login {
  protected readonly app = inject(AppStore);
  private readonly model = signal({ username: '', password: '' });
  protected readonly loginForm = form(this.model, (p) => {
    required(p.username);
    required(p.password);
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.loginForm().invalid()) return;
    this.busy.set(true);
    this.error.set('');
    const { username, password } = this.model();
    try {
      if (this.app.needsSetup()) await api.setup(username.trim(), password);
      else await api.login(username.trim(), password);
      await this.app.load();
    } catch (e) {
      this.error.set(errorMessage(e, 'Sign in failed'));
    } finally {
      this.busy.set(false);
    }
  }

  protected switched(state: VaultState): void {
    void this.app.vaultSwitched(state);
  }
}
