import { CdkDragDrop, DragDropModule } from '@angular/cdk/drag-drop';
import { Component, computed, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatDialog } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { Issue, IssueType, Sprint, SprintStatus, StatusCategory } from '../../../gen/jira/v1/jira_pb';
import { semanticMatches } from '../../core/semantic-search';
import { ProjectStore } from '../../core/project.store';
import { rankAt } from '../../core/rank';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { IssueCard } from '../issue-detail/issue-card';
import { IssueDialogs } from '../issue-detail/issue-dialogs';
import { SprintDialog, SprintDialogData } from './sprint-dialog';
import { I18n, TPipe } from '../../core/i18n';

const BACKLOG = 'backlog';

/** Case-insensitive title/key substring match; `q` must already be lower-cased. */
function plainMatch(i: Issue, q: string): boolean {
  return i.title.toLowerCase().includes(q) || i.key.toLowerCase().includes(q);
}

@Component({
  selector: 'app-backlog',
  imports: [DragDropModule, FormsModule, IssueCard, MatIconModule, TPipe],
  styles: `
    .head { display: flex; align-items: flex-start; gap: 16px; margin-bottom: 24px; }
    .head h1 { margin: 0; font: 600 24px/32px Roboto, sans-serif; }
    .head p { margin: 4px 0 0; font: 400 14px/20px Roboto, sans-serif; }
    .search { position: relative; width: 256px; align-self: center; }
    .search mat-icon { position: absolute; top: 9px; left: 10px; font-size: 18px; width: 18px; height: 18px; pointer-events: none; color: var(--mat-sys-on-surface-variant); }
    .search input { box-sizing: border-box; width: 100%; height: 36px; padding: 0 12px 0 36px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant);
      background: var(--mat-sys-surface-container-lowest); color: var(--mat-sys-on-surface); font: 400 14px/20px Roboto, sans-serif; }
    .search input:focus-visible { outline: 2px solid var(--mat-sys-primary); outline-offset: -1px; }
    .layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 16px; align-items: start; }
    @media (max-width: 800px) { .layout { grid-template-columns: 1fr; } }
    .box { box-sizing: border-box; border: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container); }

    aside { border-radius: 12px; padding: 12px; }
    aside header { display: flex; align-items: center; justify-content: space-between; padding: 0 4px 8px; margin-bottom: 8px; border-bottom: 1px solid var(--mat-sys-outline-variant); }
    aside h2 { margin: 0; font: 600 15px/20px Roboto, sans-serif; }
    aside .total, .epic-item .n { font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; color: var(--mat-sys-on-surface-variant); }
    .epic-item { display: flex; align-items: center; gap: 8px; width: 100%; height: 32px; padding: 0 10px; margin-bottom: 4px; border: 0; border-radius: 8px;
      background: none; color: var(--mat-sys-on-surface); cursor: pointer; text-align: left; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .epic-item:hover { background: var(--mat-sys-surface-container-highest); }
    .epic-item.on { background: var(--mat-sys-secondary-container); color: var(--mat-sys-on-secondary-container); }
    .epic-item.on .n { color: inherit; }
    .epic-item mat-icon { font-size: 16px; width: 16px; height: 16px; color: #7c3aed; }
    .epic-item .name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

    .panel { border-radius: 16px; padding: 16px; margin-bottom: 16px; }
    .panel header { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; min-height: 32px; }
    .panel h2 { margin: 0 4px 0 0; font: 600 16px/24px Roboto, sans-serif; }
    .chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 9999px; font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px;
      background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface-variant); }
    .chip.active { background: var(--mat-sys-primary-container); color: var(--mat-sys-on-primary-container); }
    .chip.active::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--mat-sys-primary); }
    .chip.pts { background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface); font-size: 12px; font-weight: 500; padding: 2px 8px; }
    .dates { font: 400 12px/16px Roboto, sans-serif; }
    .goal { margin: 0 0 12px; font: 400 12px/16px Roboto, sans-serif; }
    .list { min-height: 44px; display: flex; flex-direction: column; gap: 8px; }
    .empty { display: grid; place-items: center; box-sizing: border-box; height: 72px; margin: 0; border: 2px dashed var(--mat-sys-outline-variant); border-radius: 8px; font: 400 14px/20px Roboto, sans-serif; }
    .drop-zone { box-sizing: border-box; height: 48px; border: 2px dashed color-mix(in srgb, var(--mat-sys-primary) 50%, transparent); border-radius: 8px;
      background: color-mix(in srgb, var(--mat-sys-primary) 5%, transparent); }
    .cdk-drag-preview { box-shadow: var(--mat-sys-level3); border-radius: 8px; }
    .quick { display: flex; gap: 8px; margin-top: 12px; }
    .quick input { flex: 1; box-sizing: border-box; height: 40px; padding: 0 12px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant);
      background: var(--mat-sys-surface-container-lowest); color: inherit; font: 400 14px/20px Roboto, sans-serif; }
    .quick input:focus-visible { outline: 2px solid var(--mat-sys-primary); outline-offset: -1px; }
  `,
  template: `
    <div class="page">
      <div class="head">
        <div>
          <h1>{{ 'Backlog' | t }}</h1>
          <p class="muted">{{ 'Plan upcoming sprints and prioritize issues across epics.' | t }}</p>
        </div>
        <span class="spacer"></span>
        <label class="search"><mat-icon>search</mat-icon>
          <input type="search" [placeholder]="'Search' | t" [attr.aria-label]="'Search' | t" [ngModel]="search()" (ngModelChange)="search.set($event)" />
        </label>
        <button class="btn" (click)="sprintDialog({ mode: 'create' })"><mat-icon>add</mat-icon>{{ 'Create sprint' | t }}</button>
      </div>
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      <div class="layout" cdkDropListGroup>
        <aside class="box" [attr.aria-label]="'Epics' | t">
          <header><h2>{{ 'Epics' | t }}</h2><span class="total">{{ epics().length }}</span></header>
          <button class="epic-item" [class.on]="!epic()" (click)="epic.set('')">
            <span class="name">{{ 'All issues' | t }}</span><span class="n">{{ epicCount('') }}</span>
          </button>
          @for (e of epics(); track e.id) {
            <button class="epic-item" [class.on]="epic() === e.id" (click)="epic.set(e.id)">
              <mat-icon>bolt</mat-icon><span class="name">{{ e.title }}</span><span class="n">{{ epicCount(e.id) }}</span>
            </button>
          }
        </aside>
        <main>
          @for (s of openSprints(); track s.id) {
            <section class="panel box" [attr.aria-label]="s.name">
              <header>
                <h2>{{ s.name }}</h2>
                <span class="chip" [class.active]="s.status === active">{{ (s.status === active ? 'Active' : 'Planned') | t }}</span>
                @if (s.startDate) { <span class="dates muted">{{ fmt(s.startDate) }} – {{ fmt(s.endDate) }}</span> }
                <span class="chip pts" [attr.title]="'Story points' | t">{{ '{n} pts' | t: { n: points(s.id) } }}</span>
                <span class="spacer"></span>
                @if (s.status === active) {
                  <button class="btn outline sm" (click)="complete(s)">{{ 'Complete sprint' | t }}</button>
                } @else {
                  <button class="btn tonal sm" (click)="sprintDialog({ mode: 'start', sprint: s })" [disabled]="!!store.activeSprint()"
                          [title]="store.activeSprint() ? ('Complete the active sprint first' | t) : ''">{{ 'Start sprint' | t }}</button>
                  <button class="icon-btn" (click)="sprintDialog({ mode: 'edit', sprint: s })" [attr.aria-label]="'Edit sprint' | t"><mat-icon>edit</mat-icon></button>
                  <button class="icon-btn" (click)="deleteSprint(s)" [attr.aria-label]="'Delete sprint' | t"><mat-icon>delete</mat-icon></button>
                }
              </header>
              @if (s.goal) { <p class="goal muted">{{ s.goal }}</p> }
              <div class="list" cdkDropList [id]="s.id" [cdkDropListData]="s.id" (cdkDropListDropped)="drop($event)">
                @for (i of lists().get(s.id) ?? []; track i.id) {
                  <app-issue-card cdkDrag variant="row" [cdkDragData]="i" [issue]="i" [epics]="epicMap()" (click)="open(i)" (keydown.enter)="open(i)">
                    <div *cdkDragPlaceholder class="drop-zone"></div>
                  </app-issue-card>
                } @empty { <p class="empty muted">{{ 'Drag issues here to plan this sprint.' | t }}</p> }
              </div>
            </section>
          }
          <section class="panel box" [attr.aria-label]="'Backlog' | t">
            <header><h2>{{ 'Backlog' | t }}</h2><span class="chip pts">{{ '{n} pts' | t: { n: points(backlogId) } }}</span></header>
            <div class="list" cdkDropList [id]="backlogId" [cdkDropListData]="backlogId" (cdkDropListDropped)="drop($event)">
              @for (i of lists().get(backlogId) ?? []; track i.id) {
                <app-issue-card cdkDrag variant="row" [cdkDragData]="i" [issue]="i" [epics]="epicMap()" (click)="open(i)" (keydown.enter)="open(i)">
                  <div *cdkDragPlaceholder class="drop-zone"></div>
                </app-issue-card>
              } @empty { <p class="empty muted">{{ 'The backlog is empty.' | t }}</p> }
            </div>
            <div class="quick">
              <input [placeholder]="'What needs to be done?' | t" [attr.aria-label]="'New issue title' | t" [(ngModel)]="quickTitle" (keydown.enter)="quickCreate()" />
              <button class="btn" (click)="quickCreate()" [disabled]="!quickTitle.trim()">{{ 'Create' | t }}</button>
              <button class="btn outline" (click)="createFull()">{{ 'More…' | t }}</button>
            </div>
          </section>
          @if (related().length) {
            <section class="box panel" [attr.aria-label]="'Related' | t">
              <header><h2>{{ 'Related' | t }}</h2><span class="chip">{{ related().length }}</span></header>
              <div class="list">
                @for (i of related(); track i.id) {
                  <app-issue-card variant="row" [issue]="i" [epics]="epicMap()" (click)="open(i)" (keydown.enter)="open(i)" />
                }
              </div>
            </section>
          }
        </main>
      </div>
    </div>
  `,
})
export class Backlog {
  protected readonly store = inject(ProjectStore);
  private readonly rpc = inject(Rpc);
  private readonly dialogs = inject(IssueDialogs);
  private readonly matDialog = inject(MatDialog);
  private readonly i18n = inject(I18n);

  protected readonly backlogId = BACKLOG;
  protected readonly active = SprintStatus.ACTIVE;
  protected readonly issues = signal<Issue[]>([]);
  protected readonly error = signal('');
  protected readonly epic = signal('');
  protected readonly search = signal('');
  private readonly semantic = semanticMatches(() => this.search());
  protected quickTitle = '';

  protected readonly openSprints = computed(() => this.store.sprints().filter((s) => s.status !== SprintStatus.CLOSED).sort((a, b) => b.status - a.status));
  protected readonly epics = computed(() => this.issues().filter((i) => i.type === IssueType.EPIC));
  protected readonly epicMap = computed(() => new Map(this.epics().map((e) => [e.id, e])));

  /** Non-epic issues grouped by sprint id (or 'backlog'), filtered by the selected epic, ordered by rank. */
  protected readonly lists = computed(() => {
    const q = this.search().trim().toLowerCase();
    const map = new Map<string, Issue[]>();
    for (const i of this.issues()) {
      if (i.type === IssueType.EPIC || (this.epic() && i.epicId !== this.epic())) continue;
      if (q && !plainMatch(i, q)) continue;
      const key = i.sprintId || BACKLOG;
      (map.get(key) ?? map.set(key, []).get(key)!).push(i);
    }
    for (const l of map.values()) l.sort((a, b) => a.rank - b.rank);
    return map;
  });

  /** Semantic matches the plain filter did not already show, best match first. */
  protected readonly related = computed(() => {
    const q = this.search().trim().toLowerCase();
    if (!q) return [];
    const known = new Map(this.issues().map((i) => [i.id, i]));
    const out: Issue[] = [];
    for (const m of this.semantic()) {
      const i = known.get(m.id);
      if (!i || i.type === IssueType.EPIC || plainMatch(i, q)) continue;
      if (this.epic() && i.epicId !== this.epic()) continue;
      out.push(i);
    }
    return out;
  });

  constructor() {
    effect(() => {
      const p = this.store.current();
      if (p) void this.load(p.id);
    });
  }

  private loadSeq = 0;

  private async load(projectId: string): Promise<void> {
    const seq = ++this.loadSeq;
    try {
      const res = await this.rpc.issue.listIssues({ projectId });
      if (seq !== this.loadSeq) return; // a newer load is in flight
      this.issues.set(res.issues);
      this.error.set('');
    } catch (e) {
      if (seq === this.loadSeq) this.error.set(errorMessage(e));
    }
  }

  private reload(): Promise<void> {
    const p = this.store.current();
    return p ? this.load(p.id) : Promise.resolve();
  }

  /** Number of non-epic issues under an epic ('' = all issues). */
  protected epicCount(epicId: string): number {
    return this.issues().filter((i) => i.type !== IssueType.EPIC && (!epicId || i.epicId === epicId)).length;
  }

  protected fmt(date: string): string {
    return this.i18n.shortDate(date);
  }

  protected points(key: string): number {
    return (this.lists().get(key) ?? []).reduce((n, i) => n + i.storyPoints, 0);
  }

  protected async drop(ev: CdkDragDrop<string>): Promise<void> {
    const issue = ev.item.data as Issue;
    const target = ev.container.data;
    const sprintId = target === BACKLOG ? '' : target;
    const ranks = (this.lists().get(target) ?? []).filter((i) => i.id !== issue.id).map((i) => i.rank);
    const rank = rankAt(ranks, ev.currentIndex);
    if (sprintId === issue.sprintId && rank === issue.rank) return;

    const before = this.issues();
    const seq = this.loadSeq;
    this.issues.set(before.map((i) => (i.id === issue.id ? ({ ...i, sprintId, rank } as Issue) : i)));
    try {
      await this.rpc.issue.moveIssue({ id: issue.id, sprintId, updateSprint: true, rank });
      this.error.set('');
    } catch (e) {
      if (seq === this.loadSeq) this.issues.set(before); // a newer load already replaced the list
      this.error.set(errorMessage(e));
    }
  }

  protected async open(i: Issue): Promise<void> {
    if (await this.dialogs.open(i.id)) await this.reload();
  }

  protected async createFull(): Promise<void> {
    if (await this.dialogs.create({})) await this.reload();
  }

  protected async quickCreate(): Promise<void> {
    const title = this.quickTitle.trim();
    const p = this.store.current();
    if (!title || !p) return;
    this.quickTitle = '';
    try {
      await this.rpc.issue.createIssue({ projectId: p.id, title, type: IssueType.STORY });
      await this.reload();
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected async sprintDialog(data: SprintDialogData): Promise<void> {
    await this.matDialog.open(SprintDialog, { data, width: '448px', maxWidth: '96vw', panelClass: 'figma-dialog' }).afterClosed().toPromise();
  }

  protected async complete(s: Sprint): Promise<void> {
    const done = new Set(this.store.statuses().filter((st) => st.category === StatusCategory.DONE).map((st) => st.id));
    const unfinished = this.issues().filter((i) => i.sprintId === s.id && i.type !== IssueType.EPIC && !done.has(i.statusId)).length;
    await this.matDialog.open(SprintDialog, { data: { mode: 'complete', sprint: s, unfinished } satisfies SprintDialogData, width: '448px', maxWidth: '96vw', panelClass: 'figma-dialog' })
      .afterClosed().toPromise();
    await this.reload();
  }

  protected async deleteSprint(s: Sprint): Promise<void> {
    if (!confirm(this.i18n.t('Delete "{name}"? Its issues return to the backlog.', { name: s.name }))) return;
    try {
      await this.rpc.sprint.deleteSprint({ id: s.id });
      await this.store.refresh();
      await this.reload();
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }
}
