import { Component, computed, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { RetroCategory, RetroItem, SprintStatus } from '../../../gen/jira/v1/common_pb';
import { renderMarkdown } from '../../core/markdown';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { TPipe } from '../../core/i18n';

const COLUMNS = [
  { cat: RetroCategory.KEEP, title: 'Keep', icon: 'thumb_up', color: '#16a34a' },
  { cat: RetroCategory.PROBLEM, title: 'Problem', icon: 'warning', color: '#dc2626' },
  { cat: RetroCategory.TRY, title: 'Try', icon: 'lightbulb', color: '#d97706' },
];

@Component({
  selector: 'app-retro',
  imports: [FormsModule, MatIconModule, TPipe],
  styles: `
    .head { display: flex; align-items: flex-start; gap: 12px; }
    .head > div:first-child { flex: 1; }
    .head .sel { width: 190px; }
    .head .sel select { height: 40px; }
    .head .sel mat-icon { top: 11px; }
    .cols { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 16px; align-items: start; margin-bottom: 20px; }
    @media (max-width: 800px) { .cols { grid-template-columns: 1fr; } }
    .col { display: flex; flex-direction: column; gap: 12px; padding: 12px; border-radius: 12px; background: var(--mat-sys-surface-container); }
    .col header { display: flex; align-items: center; gap: 8px; padding: 0 4px; }
    .col header mat-icon { font-size: 20px; width: 20px; height: 20px; }
    .col h2 { flex: 1; margin: 0; font: 600 15px/20px Roboto, sans-serif; }
    .count { padding: 2px 8px; border-radius: 9999px; background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface-variant); font: 500 12px/16px Roboto, sans-serif; }
    .item { padding: 12px; }
    .item p { margin: 0 0 10px; font: 400 14px/20px Roboto, sans-serif; overflow-wrap: anywhere; }
    .item footer { display: flex; align-items: center; gap: 4px; padding-top: 8px; border-top: 1px solid var(--mat-sys-outline-variant); font: 400 12px/16px Roboto, sans-serif; }
    .item .voted { color: var(--mat-sys-primary); }
    .item .n { min-width: 16px; text-align: center; font: 500 12px/16px Roboto, sans-serif; }
    .icon-btn { width: 24px; height: 24px; color: var(--mat-sys-on-surface); }
    .icon-btn mat-icon { font-size: 18px; width: 18px; height: 18px; }
    .add { display: flex; gap: 8px; }
    .add .btn { height: 40px; padding: 0 14px; font-size: 12px; letter-spacing: .2px; }
    .ai-box { padding: 20px; border-radius: 12px; font: 400 14px/20px Roboto, sans-serif; }
    .ai-box h2 { display: flex; align-items: center; gap: 8px; margin: 0 0 12px; font: 600 14px/20px Roboto, sans-serif; }
    .ai-box h2 mat-icon { color: var(--mat-sys-primary); font-size: 20px; width: 20px; height: 20px; }
    .ai-box h3 { margin: 16px 0 6px; font: 600 14px/20px Roboto, sans-serif; }
    .ai-box ul { margin: 0; padding-left: 20px; list-style: none; }
    .ai-box li { padding: 2px 0; }
    .sum { max-width: 560px; } .sum :first-child { margin-top: 0; } .sum :last-child { margin-bottom: 0; }
  `,
  template: `
    <div class="page">
      <div class="head">
        <div class="page-head">
          <h1>{{ 'Retrospective' | t }}</h1>
          <p class="muted">{{ 'Capture what worked, what slowed the sprint down, and concrete experiments to try next.' | t }}</p>
        </div>
        @if (sprints().length) {
          <label class="sel"><select [attr.aria-label]="'Sprint' | t" [ngModel]="sprintId()" (ngModelChange)="sprintId.set($event)">
            @for (s of sprints(); track s.id) { <option [ngValue]="s.id">{{ s.name }}{{ s.status === active ? ' (' + ('Active' | t) + ')' : '' }}</option> }
          </select><mat-icon>expand_more</mat-icon></label>
        }
        <button class="btn" (click)="summarize()" [disabled]="busy() || !items().length"><mat-icon>auto_awesome</mat-icon>{{ 'Summarize with AI' | t }}</button>
      </div>
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      @if (!sprints().length) { <p class="muted">{{ 'Start a sprint to hold a retrospective.' | t }}</p> }
      @else {
        <div class="cols">
          @for (c of columns; track c.cat) {
            <section class="col" [attr.aria-label]="c.title">
              <header>
                <mat-icon [style.color]="c.color">{{ c.icon }}</mat-icon><h2>{{ c.title | t }}</h2>
                <span class="count">{{ byCategory().get(c.cat)?.length ?? 0 }}</span>
              </header>
              @for (i of byCategory().get(c.cat) ?? []; track i.id) {
                <div class="box item">
                  <p>{{ i.content }}</p>
                  <footer>
                    <span class="muted" style="flex:1">{{ i.authorName }}</span>
                    <!-- One vote per person: the button toggles the caller's vote. -->
                    <button class="icon-btn" [class.voted]="i.votedByMe" [attr.aria-pressed]="i.votedByMe" (click)="vote(i)"
                      [attr.aria-label]="(i.votedByMe ? 'Remove vote' : 'Vote') | t"><mat-icon>thumb_up</mat-icon></button>
                    <span class="n">{{ i.votes }}</span>
                    <button class="icon-btn" (click)="remove(i)" [attr.aria-label]="'Delete item' | t"><mat-icon>delete_outline</mat-icon></button>
                  </footer>
                </div>
              }
              <div class="add">
                <input class="input" [placeholder]="'Add to {name}…' | t: { name: (c.title | t) }" [attr.aria-label]="'Add to {name}' | t: { name: (c.title | t) }" [(ngModel)]="drafts[c.cat]" (keydown.enter)="add(c.cat)" />
                <button class="btn tonal" (click)="add(c.cat)" [disabled]="!drafts[c.cat]?.trim()">{{ 'Add' | t }}</button>
              </div>
            </section>
          }
        </div>
        @if (summary(); as s) {
          <section class="box ai-box" [attr.aria-label]="'AI summary' | t">
            <h2><mat-icon>auto_awesome</mat-icon>{{ 'AI summary' | t }}</h2>
            <div class="sum" [innerHTML]="html()"></div>
            @if (s.actionItems.length) { <h3>{{ 'Action items' | t }}</h3><ul>@for (a of s.actionItems; track a) { <li>{{ a }}</li> }</ul> }
          </section>
        }
      }
    </div>
  `,
})
export class Retro {
  private readonly store = inject(ProjectStore);
  private readonly rpc = inject(Rpc);

  protected readonly columns = COLUMNS;
  protected readonly active = SprintStatus.ACTIVE;
  protected readonly sprintId = signal('');
  protected readonly items = signal<RetroItem[]>([]);
  protected readonly error = signal('');
  protected readonly busy = signal(false);
  protected readonly summary = signal<{ summary: string; actionItems: string[] } | null>(null);
  protected readonly html = computed(() => renderMarkdown(this.summary()?.summary ?? ''));
  protected readonly drafts: Record<number, string> = {};
  protected readonly sprints = computed(() => this.store.sprints().filter((s) => s.status !== SprintStatus.FUTURE));
  protected readonly byCategory = computed(() => {
    const m = new Map<number, RetroItem[]>();
    for (const i of this.items()) (m.get(i.category) ?? m.set(i.category, []).get(i.category)!).push(i);
    return m;
  });

  constructor() {
    effect(() => {
      const list = this.sprints();
      if (list.length && !list.some((s) => s.id === this.sprintId())) this.sprintId.set(list[list.length - 1].id);
    });
    effect(() => {
      const id = this.sprintId();
      this.summary.set(null);
      if (id) void this.load(id);
    });
  }

  private async load(sprintId: string): Promise<void> {
    try {
      const r = await this.rpc.retro.listRetroItems({ sprintId });
      if (this.sprintId() === sprintId) this.items.set(r.items);
      this.error.set('');
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  /** Runs a mutation, then reloads the list for the sprint that is currently selected. */
  private async mutate(fn: () => Promise<unknown>): Promise<void> {
    try {
      await fn();
      await this.load(this.sprintId());
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected add(category: number): Promise<void> {
    const content = (this.drafts[category] ?? '').trim();
    if (!content) return Promise.resolve();
    this.drafts[category] = '';
    return this.mutate(() => this.rpc.retro.createRetroItem({ sprintId: this.sprintId(), category, content }));
  }
  protected vote(i: RetroItem): Promise<void> { return this.mutate(() => this.rpc.retro.voteRetroItem({ id: i.id, delta: i.votedByMe ? -1 : 1 })); }
  protected remove(i: RetroItem): Promise<void> { return this.mutate(() => this.rpc.retro.deleteRetroItem({ id: i.id })); }

  protected async summarize(): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    try {
      this.summary.set(await this.rpc.ai.summarizeRetro({ sprintId: this.sprintId() }));
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.busy.set(false);
    }
  }
}
