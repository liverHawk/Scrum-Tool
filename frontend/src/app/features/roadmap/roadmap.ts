import { DecimalPipe } from '@angular/common';
import { Component, computed, effect, inject, signal } from '@angular/core';
import { MatIconModule } from '@angular/material/icon';
import { Issue, StatusCategory } from '../../../gen/jira/v1/common_pb';
import { EpicRoadmapItem } from '../../../gen/jira/v1/report_pb';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { TYPE_META } from '../../core/ui';
import { IssueDialogs } from '../issue-detail/issue-dialogs';
import { I18n, TPipe } from '../../core/i18n';

const DAY = 864e5;
const t = (d: string) => (d ? Date.parse(d + 'T00:00:00Z') : NaN);

interface Bar { item: EpicRoadmapItem; left: number; width: number; pct: number; dated: boolean; children: ChildBar[] }

interface Month { label: string; left: number; width: number }
interface ChildBar { issue: Issue; left: number; width: number; pct: number; color: string; dated: boolean }

@Component({
  selector: 'app-roadmap',
  imports: [DecimalPipe, MatIconModule, TPipe],
  styles: `
    .head h1 { margin: 0; font: 600 24px/32px Roboto, sans-serif; }
    .head p { margin: 4px 0 24px; font: 400 14px/20px Roboto, sans-serif; }
    .chart { position: relative; border: 1px solid var(--mat-sys-outline-variant); border-radius: 12px; overflow: hidden; background: var(--mat-sys-surface-container-lowest); }
    .line { display: grid; grid-template-columns: 220px minmax(0, 1fr); }
    .cell-l { display: flex; align-items: center; gap: 8px; min-width: 0; padding: 0 16px; border-right: 1px solid var(--mat-sys-outline-variant); }
    .cell-r { position: relative; min-width: 0; }
    .axis { height: 48px; background: var(--mat-sys-surface-container); border-bottom: 1px solid var(--mat-sys-outline-variant); }
    .axis .cell-l { font: 600 14px/20px Roboto, sans-serif; }
    .month { position: absolute; top: 0; bottom: 0; display: flex; align-items: center; padding-left: 12px; box-sizing: border-box;
      border-left: 1px solid var(--mat-sys-outline-variant); font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; color: var(--mat-sys-on-surface-variant); white-space: nowrap; }
    .month:first-child { border-left: 0; }
    .today-pill { position: absolute; top: 4px; transform: translateX(-50%); z-index: 3; padding: 2px 8px; border-radius: 9999px;
      background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); font: 600 11px/16px Roboto, sans-serif; letter-spacing: .3px; }
    .today-line { position: absolute; top: 0; bottom: 0; width: 2px; margin-left: -1px; z-index: 2; background: var(--mat-sys-primary); opacity: .7; pointer-events: none; }
    .overlay { position: absolute; top: 0; bottom: 0; left: 220px; right: 0; pointer-events: none; }

    .epic { height: 49px; border-bottom: 1px solid var(--mat-sys-outline-variant); }
    .epic.last, .child.last { border-bottom: 0; }
    .twisty { display: grid; place-items: center; width: 20px; height: 20px; flex: none; border: 0; padding: 0; background: none; color: var(--mat-sys-on-surface-variant); cursor: pointer; }
    .twisty mat-icon { font-size: 18px; width: 18px; height: 18px; }
    .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font: 500 14px/20px Roboto, sans-serif; }
    .bolt { font-size: 18px; width: 18px; height: 18px; flex: none; color: #7c3aed; }

    .child { height: 41px; border-bottom: 1px solid var(--mat-sys-outline-variant); cursor: pointer; }
    .child:hover .cell-l, .child:hover .cell-r { background: var(--mat-sys-surface-container-low); }
    .child .cell-l { padding-left: 44px; gap: 6px; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .child .cell-l mat-icon { font-size: 16px; width: 16px; height: 16px; flex: none; }
    .child .key { flex: none; }
    .child .ttl { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .none { margin-left: 16px; padding: 4px 12px; font: 400 12px/16px Roboto, sans-serif; }

    .bar { position: absolute; top: 12px; height: 24px; box-sizing: border-box; border-radius: 6px; overflow: hidden; min-width: 8px;
      background: color-mix(in srgb, var(--c) 20%, transparent); border: 1px solid color-mix(in srgb, var(--c) 35%, transparent); }
    .child .bar { top: 12px; height: 16px; border-radius: 4px; }
    .fill { height: 100%; display: flex; align-items: center; padding-left: 8px; box-sizing: border-box; background: var(--c); color: #fff; font: 600 11px/16px Roboto, sans-serif; letter-spacing: .3px; white-space: nowrap; overflow: hidden; }
    .nodates { position: absolute; top: 12px; left: 16px; display: inline-flex; align-items: center; gap: 6px; padding: 2px 10px; border-radius: 9999px;
      background: var(--mat-sys-surface-container-high); color: var(--mat-sys-on-surface-variant); font: 500 12px/20px Roboto, sans-serif; letter-spacing: .2px; }
    .nodates mat-icon { font-size: 14px; width: 14px; height: 14px; }
  `,
  template: `
    <div class="page">
      <div class="head">
        <h1>{{ 'Roadmap' | t }}</h1>
        <p class="muted">{{ 'Track epic schedules, completion progress, and child issue timelines.' | t }}</p>
      </div>
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      @if (!bars().length) { <p class="muted">{{ 'No epics yet. Create an issue of type Epic with start and due dates.' | t }}</p> }
      @else {
        <div class="chart">
          <div class="line axis">
            <div class="cell-l">{{ 'Epics' | t }}</div>
            <div class="cell-r">
              @for (m of months(); track m.label) { <span class="month" [style.left.%]="m.left" [style.width.%]="m.width">{{ m.label }}</span> }
              @if (todayLeft() !== null) { <span class="today-pill" [style.left.%]="todayLeft()">{{ 'Today' | t }}</span> }
            </div>
          </div>
          @for (b of bars(); track b.item.epic!.id; let last = $last) {
            <div class="line epic" [class.last]="last && !open().has(b.item.epic!.id)">
              <div class="cell-l" [title]="b.item.epic!.title">
                <button class="twisty" (click)="toggle(b.item.epic!.id)" [attr.aria-expanded]="open().has(b.item.epic!.id)" [attr.aria-label]="'Toggle {name}' | t: { name: b.item.epic!.title }">
                  <mat-icon>{{ open().has(b.item.epic!.id) ? 'expand_more' : 'chevron_right' }}</mat-icon></button>
                <mat-icon class="bolt">bolt</mat-icon>
                <span class="name">{{ b.item.epic!.title }}</span>
              </div>
              <div class="cell-r">
                @if (b.dated) {
                  <div class="bar" style="--c: #7c3aed" [style.left.%]="b.left" [style.width.%]="b.width"
                       [title]="'{done}/{total} issues · {pdone}/{ptotal} pts' | t: { done: b.item.doneIssues, total: b.item.totalIssues, pdone: b.item.donePoints, ptotal: b.item.totalPoints }">
                    <div class="fill" [style.width.%]="b.pct">@if (b.pct >= 25) { {{ b.pct | number: '1.0-0' }}% }</div></div>
                } @else { <span class="nodates"><mat-icon>event_busy</mat-icon>{{ 'No dates set' | t }}</span> }
              </div>
            </div>
            @if (open().has(b.item.epic!.id)) {
              @for (c of b.children; track c.issue.id; let cl = $last) {
                <div class="line child" [class.last]="last && cl" (click)="openIssue(c.issue.id)" (keydown.enter)="openIssue(c.issue.id)" tabindex="0">
                  <div class="cell-l" [title]="c.issue.key + ' ' + c.issue.title">
                    <mat-icon [style.color]="typeMeta[c.issue.type].color">{{ typeMeta[c.issue.type].icon }}</mat-icon>
                    <span class="key">{{ c.issue.key }}</span><span class="ttl">{{ c.issue.title }}</span>
                  </div>
                  <div class="cell-r">
                    @if (c.dated) {
                      <div class="bar" [style.--c]="c.color" [style.left.%]="c.left" [style.width.%]="c.width"><div class="fill" [style.width.%]="c.pct"></div></div>
                    }
                  </div>
                </div>
              } @empty { <div class="line child" [class.last]="last"><div class="cell-l"><span class="muted none">{{ 'No issues in this epic.' | t }}</span></div><div class="cell-r"></div></div> }
            }
          }
          <div class="overlay">
            @if (todayLeft() !== null) { <span class="today-line" [style.left.%]="todayLeft()"></span> }
          </div>
        </div>
      }
    </div>
  `,
})
export class Roadmap {
  private readonly store = inject(ProjectStore);
  private readonly rpc = inject(Rpc);
  private readonly dialogs = inject(IssueDialogs);
  private readonly i18n = inject(I18n);
  protected readonly typeMeta = TYPE_META;

  protected readonly items = signal<EpicRoadmapItem[]>([]);
  protected readonly error = signal('');
  protected readonly open = signal<ReadonlySet<string>>(new Set());

  /** Month-aligned time range covering every dated epic/child and today (at least three months wide). */
  private readonly range = computed(() => {
    const dates = this.items()
      .flatMap((i) => [i.epic!, ...i.children].flatMap((x) => [t(x.startDate), t(x.dueDate)]))
      .filter((n) => !isNaN(n));
    const today = Date.now();
    const min = new Date(Math.min(today, ...dates));
    const max = new Date(Math.max(today, ...dates));
    const lo = Date.UTC(min.getUTCFullYear(), min.getUTCMonth(), 1);
    let hi = Date.UTC(max.getUTCFullYear(), max.getUTCMonth() + 1, 1);
    const minHi = Date.UTC(min.getUTCFullYear(), min.getUTCMonth() + 3, 1);
    if (hi < minHi) hi = minHi;
    return { lo, span: hi - lo };
  });

  private place(startStr: string, dueStr: string): { dated: boolean; left: number; width: number } {
    const { lo, span } = this.range();
    const s = t(startStr);
    const e = t(dueStr);
    const dated = !isNaN(s) || !isNaN(e);
    const start = isNaN(s) ? e : s;
    const end = isNaN(e) ? s : e;
    return { dated, left: dated ? ((start - lo) / span) * 100 : 0, width: dated ? ((end - start + DAY) / span) * 100 : 0 };
  }

  protected readonly bars = computed<Bar[]>(() =>
    this.items().map((item) => {
      const pct = item.totalPoints > 0 ? (item.donePoints / item.totalPoints) * 100 : item.totalIssues > 0 ? (item.doneIssues / item.totalIssues) * 100 : 0;
      const children = item.children.map<ChildBar>((issue) => ({
        issue,
        ...this.place(issue.startDate, issue.dueDate),
        pct: issue.subtaskCount > 0 ? (issue.subtaskDoneCount / issue.subtaskCount) * 100 : this.isDone(issue) ? 100 : 0,
        color: this.store.statusById().get(issue.statusId)?.color || '#64748b',
      }));
      return { item, pct, children, ...this.place(item.epic!.startDate, item.epic!.dueDate) };
    }),
  );

  private isDone(i: Issue): boolean {
    return this.store.statusById().get(i.statusId)?.category === StatusCategory.DONE;
  }

  protected readonly todayLeft = computed(() => {
    const { lo, span } = this.range();
    return ((Date.now() - lo) / span) * 100;
  });

  protected readonly months = computed<Month[]>(() => {
    const { lo, span } = this.range();
    const out: Month[] = [];
    const d = new Date(lo);
    while (d.getTime() < lo + span) {
      const start = d.getTime();
      d.setUTCMonth(d.getUTCMonth() + 1);
      out.push({
        label: new Date(start).toLocaleDateString(this.i18n.locale(), { month: 'short', year: 'numeric', timeZone: 'UTC' }),
        left: ((start - lo) / span) * 100,
        width: ((d.getTime() - start) / span) * 100,
      });
    }
    return out;
  });

  constructor() {
    effect(() => {
      const p = this.store.current();
      if (p) void this.load(p.id);
    });
  }

  private async load(projectId: string): Promise<void> {
    try {
      this.items.set((await this.rpc.report.getEpicRoadmap({ projectId })).epics);
      this.error.set('');
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected toggle(id: string): void {
    this.open.update((s) => { const n = new Set(s); n.has(id) ? n.delete(id) : n.add(id); return n; });
  }

  protected async openIssue(id: string): Promise<void> {
    if (await this.dialogs.open(id)) await this.load(this.store.current()!.id);
  }
}
