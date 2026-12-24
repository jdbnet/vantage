import { ChangeDetectionStrategy, Component } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideTerminal } from '@ng-icons/lucide';

/** The app mark on an accent tile, so it reads on light and dark. */
@Component({
  selector: 'app-logo',
  imports: [NgIcon],
  providers: [provideIcons({ lucideTerminal })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'bg-primary text-primary-foreground inline-flex shrink-0 items-center justify-center rounded-lg',
    'aria-hidden': 'true',
  },
  template: `<ng-icon name="lucideTerminal" class="text-lg" />`,
})
export class Logo {}
