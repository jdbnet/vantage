import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucidePipette } from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { type Hsv, hexToHsv, hsvToHex, parseHex } from '../core/color';

export interface Swatch {
  name: string;
  value: string;
}

interface EyeDropperApi {
  open(): Promise<{ sRGBHex: string }>;
}

/** Preset swatches, a saturation and brightness area, a hue bar and a hex box. */
@Component({
  selector: 'app-color-picker',
  imports: [NgIcon, HlmButtonImports, HlmInputImports],
  providers: [provideIcons({ lucideCheck, lucidePipette })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'grid gap-4' },
  template: `
    <div class="flex flex-wrap gap-2" role="radiogroup" [attr.aria-label]="label() + ' presets'">
      @for (swatch of swatches(); track swatch.value) {
        <label
          class="has-focus-visible:ring-ring ring-offset-popover relative grid size-8 cursor-pointer place-items-center rounded-full ring-offset-2 transition-transform hover:scale-110 has-focus-visible:ring-2"
          [style.background-color]="swatch.value"
          [title]="swatch.name"
        >
          <input
            type="radio"
            class="sr-only"
            [name]="name"
            [value]="swatch.value"
            [checked]="value() === swatch.value"
            [attr.aria-label]="swatch.name"
            (change)="pick(swatch.value)"
          />
          @if (value() === swatch.value) {
            <ng-icon name="lucideCheck" class="text-white drop-shadow-[0_1px_2px_rgb(0_0_0/0.8)]" />
          }
        </label>
      }
    </div>

    <div class="grid gap-3 @md/picker:grid-cols-[1fr_11rem]">
      <div class="grid gap-3">
        <div
          class="focus-visible:ring-ring relative h-36 cursor-crosshair touch-none rounded-lg outline-none select-none focus-visible:ring-3"
          role="slider"
          tabindex="0"
          [attr.aria-label]="label() + ': saturation and brightness. Arrow keys adjust.'"
          aria-valuemin="0"
          aria-valuemax="100"
          [attr.aria-valuenow]="percent(hsv().s)"
          [attr.aria-valuetext]="
            'Saturation ' + percent(hsv().s) + '%, brightness ' + percent(hsv().v) + '%'
          "
          [style.background]="areaBackground()"
          (pointerdown)="drag($event)"
          (pointermove)="drag($event)"
          (keydown)="nudge($event)"
        >
          <span
            class="pointer-events-none absolute size-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white shadow-[0_0_0_1px_rgb(0_0_0/0.5)]"
            [style.left.%]="hsv().s * 100"
            [style.top.%]="(1 - hsv().v) * 100"
            [style.background-color]="value()"
          ></span>
        </div>
        <input
          type="range"
          class="hue h-3 w-full cursor-pointer appearance-none rounded-full"
          min="0"
          max="359"
          step="1"
          [attr.aria-label]="label() + ': hue'"
          [value]="hue()"
          (input)="setHue($event)"
        />
      </div>
      <div class="grid content-start gap-2">
        <div class="h-16 rounded-lg" [style.background-color]="value()" aria-hidden="true"></div>
        <div class="flex gap-2">
          <input
            hlmInput
            class="min-w-0 flex-1 font-mono uppercase"
            spellcheck="false"
            maxlength="7"
            [id]="inputId()"
            [attr.aria-label]="label() + ' as hex'"
            [value]="value()"
            (input)="typed($event)"
            (blur)="restore($event)"
            (keydown.enter)="$event.preventDefault(); restore($event)"
          />
          @if (eyeDropper) {
            <button
              hlmBtn
              type="button"
              variant="outline"
              size="icon"
              aria-label="Pick a colour from the screen"
              title="Pick from screen"
              (click)="sample()"
            >
              <ng-icon name="lucidePipette" />
            </button>
          }
        </div>
      </div>
    </div>
  `,
  styles: `
    .hue {
      background: linear-gradient(to right, #f00, #ff0, #0f0, #0ff, #00f, #f0f, #f00);
    }
    .hue::-webkit-slider-thumb {
      appearance: none;
      width: 1.1rem;
      height: 1.1rem;
      border-radius: 999px;
      background: #fff;
      border: 1px solid rgb(0 0 0 / 0.4);
      box-shadow: 0 1px 3px rgb(0 0 0 / 0.5);
    }
    .hue::-moz-range-thumb {
      width: 1.1rem;
      height: 1.1rem;
      border-radius: 999px;
      background: #fff;
      border: 1px solid rgb(0 0 0 / 0.4);
    }
  `,
})
export class ColorPicker {
  /** Lower-case #rrggbb. */
  readonly value = input.required<string>();
  readonly swatches = input<readonly Swatch[]>([]);
  readonly label = input('Colour');
  readonly inputId = input('colour-hex');
  readonly valueChange = output<string>();

  protected readonly name = `swatch-${nextId++}`;
  protected readonly eyeDropper = (window as unknown as { EyeDropper?: new () => EyeDropperApi })
    .EyeDropper;

  // Greys and black lose the hue in hex, so it is kept while the value is ours.
  protected readonly hsv = linkedSignal<string, Hsv>({
    source: this.value,
    computation: (hex, previous) =>
      previous && hsvToHex(previous.value) === hex ? previous.value : hexToHsv(hex),
  });
  protected readonly hue = computed(() => Math.round(this.hsv().h) % 360);
  protected readonly areaBackground = computed(
    () =>
      `linear-gradient(to top, #000, transparent), linear-gradient(to right, #fff, transparent), hsl(${this.hue()} 100% 50%)`,
  );

  protected percent(n: number): number {
    return Math.round(n * 100);
  }

  protected pick(hex: string): void {
    this.hsv.set(hexToHsv(hex));
    this.valueChange.emit(hex);
  }

  private move(patch: Partial<Hsv>): void {
    const next = { ...this.hsv(), ...patch };
    this.hsv.set(next);
    this.valueChange.emit(hsvToHex(next));
  }

  protected setHue(event: Event): void {
    this.move({ h: Number((event.target as HTMLInputElement).value) });
  }

  protected drag(event: PointerEvent): void {
    const area = event.currentTarget as HTMLElement;
    if (event.type === 'pointerdown') {
      if (event.button !== 0) return;
      area.setPointerCapture(event.pointerId);
      area.focus();
      event.preventDefault();
    } else if (!area.hasPointerCapture(event.pointerId)) {
      return;
    }
    const box = area.getBoundingClientRect();
    this.move({
      s: clamp((event.clientX - box.left) / box.width),
      v: clamp(1 - (event.clientY - box.top) / box.height),
    });
  }

  protected nudge(event: KeyboardEvent): void {
    const step = event.shiftKey ? 0.1 : 0.01;
    const { s, v } = this.hsv();
    const moves: Record<string, Partial<Hsv>> = {
      ArrowLeft: { s: clamp(s - step) },
      ArrowRight: { s: clamp(s + step) },
      ArrowDown: { v: clamp(v - step) },
      ArrowUp: { v: clamp(v + step) },
    };
    const patch = moves[event.key];
    if (!patch) return;
    event.preventDefault();
    this.move(patch);
  }

  protected typed(event: Event): void {
    const text = (event.target as HTMLInputElement).value;
    // Short form waits for blur, or "#abc" would jump while "#abcdef" is typed.
    if (text.replace('#', '').trim().length === 6) {
      const hex = parseHex(text);
      if (hex) this.pick(hex);
    }
  }

  protected restore(event: Event): void {
    const box = event.target as HTMLInputElement;
    const hex = parseHex(box.value);
    if (hex && hex !== this.value()) this.pick(hex);
    box.value = hex ?? this.value();
  }

  protected async sample(): Promise<void> {
    if (!this.eyeDropper) return;
    try {
      const picked = parseHex((await new this.eyeDropper().open()).sRGBHex);
      if (picked) this.pick(picked);
    } catch {
      // Cancelled with Escape.
    }
  }
}

let nextId = 0;

function clamp(n: number): number {
  return Math.min(1, Math.max(0, n));
}
