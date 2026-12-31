import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

type Span = { code: boolean; bold: boolean; text: string };
type Line = { marker: string; spans: Span[] };
type Block = { code: true; text: string } | { code: false; lines: Line[] };

function spans(text: string, bold = false): Span[] {
  return text
    .split(/(`[^`\n]+`|\*\*[^*\n]+\*\*)/)
    .filter(Boolean)
    .flatMap((part): Span[] => {
      if (part.length > 2 && part.startsWith('`') && part.endsWith('`')) return [{ code: true, bold, text: part.slice(1, -1) }];
      // Bold often wraps a file name in backticks.
      if (!bold && part.length > 4 && part.startsWith('**') && part.endsWith('**')) return spans(part.slice(2, -2), true);
      return [{ code: false, bold, text: part }];
    });
}

/** Splits out list markers, so that wrapped list items line up. */
function lines(text: string): Line[] {
  const out: Line[] = [];
  let plain: string[] = [];
  const flush = () => {
    if (plain.length) out.push({ marker: '', spans: spans(plain.join('\n')) });
    plain = [];
  };
  for (const line of text.split('\n')) {
    const item = /^\s*([-*]|\d+[.)])\s+(.*)$/.exec(line);
    if (item) {
      flush();
      out.push({ marker: /\d/.test(item[1]) ? item[1] : '•', spans: spans(item[2]) });
    } else {
      plain.push(line.replace(/^#{1,6}\s+(.*)$/, '**$1**'));
    }
  }
  flush();
  return out;
}

/**
 * The little markdown a reply uses, rendered as text nodes. A reply can quote
 * whatever a server printed, so none of it is ever treated as HTML.
 */
@Component({
  selector: 'app-ai-text',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block min-w-0 space-y-2 select-text' },
  template: `
    @for (block of blocks(); track $index) {
      @if (block.code) {
        <pre class="bg-background overflow-x-auto rounded-md p-2 font-mono text-xs">{{ block.text }}</pre>
      } @else {
        <div class="space-y-1">
          @for (line of block.lines; track $index) {
            <div class="flex gap-1.5">
              @if (line.marker) {
                <span class="min-w-4 shrink-0 text-right tabular-nums">{{ line.marker }}</span>
              }
              <p class="min-w-0 wrap-break-word whitespace-pre-wrap">@for (s of line.spans; track $index) {@if (s.code) {<code class="bg-background box-decoration-clone rounded px-1 font-mono text-xs" [class.font-semibold]="s.bold">{{ s.text }}</code>} @else {<span [class.font-semibold]="s.bold">{{ s.text }}</span>}}</p>
            </div>
          }
        </div>
      }
    }
  `,
})
export class AiText {
  readonly text = input.required<string>();

  protected readonly blocks = computed<Block[]>(() =>
    this.text()
      .split(/^```[^\n]*\n?/m)
      .flatMap((part, i): Block[] => {
        const text = part.replace(/^\n+|\n+$/g, '');
        if (!text) return [];
        return i % 2 ? [{ code: true, text }] : [{ code: false, lines: lines(text) }];
      }),
  );
}
