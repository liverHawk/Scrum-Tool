import { CdkDragDrop, DragDropModule } from '@angular/cdk/drag-drop';
import { Component, computed, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { Issue, IssuePriority, IssueType } from '../../../gen/jira/v1/jira_pb';
import { semanticMatches } from '../../core/semantic-search';
import { ProjectStore } from '../../core/project.store';
import { rankAt } from '../../core/rank';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { ISSUE_TYPES, PRIORITIES, PRIORITY_META, TYPE_META } from '../../core/ui';
import { IssueCard } from '../issue-detail/issue-card';
import { IssueDialogs } from '../issue-detail/issue-dialogs';
import { TPipe } from '../../core/i18n';

/** Case-insensitive title/key substring match; `q` must already be lower-cased. */
function plainMatch(i: Issue, q: string): boolean {
  return i.title.toLowerCase().includes(q) || i.key.toLowerCase().includes(q);
}

@Component({
  selector: 'app-board',
  imports: [DragDropModule, FormsModule, IssueCard, MatIconModule, TPipe],
  styles: `
    :host { display: block; }
    .head { display: flex; align-items: flex-start; gap: 16px; margin-bottom: 16px; }
    .head h1 { margin: 0; font: 600 24px/32px Roboto, sans-serif; }
    .head p { margin: 4px 0 0; max-width: 560px; font: 400 14px/20px Roboto, sans-serif; }
    .filters { display: flex; gap: 12px; flex-wrap: wrap; margin-bottom: 16px; }
    .search { position: relative; width: 256px; }
    .search mat-icon, .select mat-icon { position: absolute; top: 9px; font-size: 18px; width: 18px; height: 18px; pointer-events: none; color: var(--mat-sys-on-surface-variant); }
    .search mat-icon { left: 10px; }
    .select mat-icon { right: 8px; }
    .select { position: relative; }
    .filters input, .filters select { box-sizing: border-box; height: 36px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant);
      background: var(--mat-sys-surface-container-lowest); color: var(--mat-sys-on-surface); font: 500 14px/20px Roboto, sans-serif; letter-spacing: .1px; }
    .filters input { width: 100%; padding: 0 12px 0 36px; font-weight: 400; }
    .filters input::placeholder { color: var(--mat-sys-on-surface-variant); }
    .filters select { appearance: none; min-width: 112px; max-width: 200px; padding: 0 32px 0 12px; cursor: pointer; }
    .filters input:focus-visible, .filters select:focus-visible { outline: 2px solid var(--mat-sys-primary); outline-offset: -1px; }

    .related { margin-top: 8px; }
    .related h2 { display: flex; align-items: center; gap: 8px; margin: 0 0 12px; font: 600 15px/20px Roboto, sans-serif; }
    .related .chip { padding: 2px 8px; border-radius: 9999px; font: 500 11px/16px Roboto, sans-serif; background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface-variant); }
    .rel-list { display: grid; grid-template-columns: repeat(auto-fill, minmax(216px, 1fr)); gap: 12px; }
    .cols { display: grid; grid-auto-flow: column; grid-auto-columns: minmax(216px, 1fr); gap: 16px; align-items: start; overflow-x: auto; padding-bottom: 16px; }
    .col { display: flex; flex-direction: column; gap: 12px; box-sizing: border-box; min-height: 384px; padding: 12px; border-radius: 12px; background: var(--mat-sys-surface-container); }
    .col header { display: flex; align-items: center; gap: 8px; padding: 0 4px; }
    .col h2 { margin: 0; font: 600 15px/20px Roboto, sans-serif; }
    .dot { width: 10px; height: 10px; border-radius: 50%; }
    .count { padding: 2px 8px; border-radius: 9999px; background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface-variant); font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .list { flex: 1; min-height: 48px; display: flex; flex-direction: column; gap: 10px; }
    .drop-zone { display: grid; place-items: center; box-sizing: border-box; padding: 22px 14px; border-radius: 8px;
      border: 2px dashed color-mix(in srgb, var(--mat-sys-primary) 50%, transparent); background: color-mix(in srgb, var(--mat-sys-primary) 5%, transparent);
      color: var(--mat-sys-on-primary-container); font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .cdk-drag-preview { box-shadow: var(--mat-sys-level3); border-radius: 8px; }
    .cdk-drop-list-dragging .cdk-drag { transition: transform 150ms; }
  `,
  template: `
    <div class="page">
      <div class="head">
        <div>
          <h1>{{ sprint()?.name ?? 'Board' }}</h1>
          @if (sprint()?.goal) { <p class="muted">{{ sprint()!.goal }}</p> }
        </div>
        <span class="spacer"></span>
        <button class="btn" (click)="create()" [disabled]="!sprint()"><mat-icon>add</mat-icon>{{ 'Create issue' | t }}</button>
      </div>
      @if (!sprint()) {
        <p class="muted">{{ 'There is no active sprint. Start one from the Backlog.' | t }}</p>
      } @else {
        <div class="filters">
          <label class="search"><mat-icon>search</mat-icon>
            <input type="search" [placeholder]="'Search' | t" [attr.aria-label]="'Search' | t" [ngModel]="search()" (ngModelChange)="search.set($event)" />
          </label>
          <label class="select"><select [attr.aria-label]="'Type' | t" [ngModel]="type()" (ngModelChange)="type.set(+$event)">
              <option [ngValue]="0">{{ 'Type' | t }}</option>
              @for (t of types; track t) { <option [ngValue]="t">{{ typeMeta[t].label | t }}</option> }
            </select><mat-icon>expand_more</mat-icon></label>
          <label class="select"><select [attr.aria-label]="'Priority' | t" [ngModel]="priority()" (ngModelChange)="priority.set(+$event)">
              <option [ngValue]="0">{{ 'Priority' | t }}</option>
              @for (p of priorities; track p) { <option [ngValue]="p">{{ prioMeta[p].label | t }}</option> }
            </select><mat-icon>expand_more</mat-icon></label>
          <label class="select"><select [attr.aria-label]="'Epic' | t" [ngModel]="epic()" (ngModelChange)="epic.set($event)">
              <option value="">{{ 'Epic' | t }}</option>
              @for (e of epics(); track e.id) { <option [value]="e.id">{{ e.title }}</option> }
            </select><mat-icon>expand_more</mat-icon></label>
        </div>
        @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
        <div class="cols" cdkDropListGroup>
          @for (st of store.statuses(); track st.id) {
            <section class="col" [attr.aria-label]="st.name">
              <header>
                <span class="dot" [style.background]="st.color"></span>
                <h2>{{ st.name | t }}</h2>
                <span class="count">{{ columns().get(st.id)?.length ?? 0 }}</span>
              </header>
              <div class="list" cdkDropList [id]="st.id" [cdkDropListData]="st.id" (cdkDropListDropped)="drop($event)">
                @for (i of columns().get(st.id) ?? []; track i.id) {
                  <app-issue-card cdkDrag [cdkDragData]="i" [issue]="i" [epics]="epicMap()" (click)="open(i)" (keydown.enter)="open(i)">
                    <div *cdkDragPlaceholder class="drop-zone">{{ 'Drop to move to {name}' | t: { name: st.name } }}</div>
                  </app-issue-card>
                }
              </div>
            </section>
          }
        </div>
        @if (related().length) {
          <section class="related" [attr.aria-label]="'Related' | t">
            <h2>{{ 'Related' | t }}<span class="chip">{{ related().length }}</span></h2>
            <div class="rel-list">
              @for (i of related(); track i.id) {
                <app-issue-card [issue]="i" [epics]="epicMap()" (click)="open(i)" (keydown.enter)="open(i)" />
              }
            </div>
          </section>
        }
      }
    </div>
  `,
})
export class Board {
  protected readonly store = inject(ProjectStore);
  private readonly rpc = inject(Rpc);
  private readonly dialogs = inject(IssueDialogs);

  protected readonly typeMeta = TYPE_META;
  protected readonly prioMeta = PRIORITY_META;
  protected readonly types = ISSUE_TYPES.filter((t) => t !== IssueType.EPIC);
  protected readonly priorities = PRIORITIES;

  protected readonly sprint = this.store.activeSprint;
  private readonly issues = signal<Issue[]>([]);
  protected readonly epics = signal<Issue[]>([]);
  protected readonly epicMap = computed(() => new Map(this.epics().map((e) => [e.id, e])));
  protected readonly error = signal('');
  protected readonly search = signal('');
  protected readonly type = signal<number>(0);
  protected readonly priority = signal<number>(0);
  protected readonly epic = signal('');

  /** Filtered issues grouped by status, each column ordered by rank. */
  protected readonly columns = computed(() => {
    const q = this.search().trim().toLowerCase();
    const map = new Map<string, Issue[]>();
    for (const i of this.issues()) {
      if (i.type === IssueType.EPIC) continue;
      if (this.type() && i.type !== this.type()) continue;
      if (this.priority() && i.priority !== (this.priority() as IssuePriority)) continue;
      if (this.epic() && i.epicId !== this.epic()) continue;
      if (q && !plainMatch(i, q)) continue;
      (map.get(i.statusId) ?? map.set(i.statusId, []).get(i.statusId)!).push(i);
    }
    for (const l of map.values()) l.sort((a, b) => a.rank - b.rank);
    return map;
  });

  private readonly semantic = semanticMatches(() => this.search());

  /** Semantic matches on this board that the plain filter did not already show, best match first. */
  protected readonly related = computed(() => {
    const q = this.search().trim().toLowerCase();
    if (!q) return [];
    const onBoard = new Map(this.issues().map((i) => [i.id, i]));
    const out: Issue[] = [];
    for (const m of this.semantic()) {
      const i = onBoard.get(m.id);
      if (!i || i.type === IssueType.EPIC || plainMatch(i, q)) continue;
      if (this.type() && i.type !== this.type()) continue;
      if (this.priority() && i.priority !== (this.priority() as IssuePriority)) continue;
      if (this.epic() && i.epicId !== this.epic()) continue;
      out.push(i);
    }
    return out;
  });

  constructor() {
    effect(() => {
      const s = this.sprint();
      const p = this.store.current();
      if (s && p) void this.load(p.id, s.id);
      else this.issues.set([]);
    });
  }

  /** Bumped per load so a slow, older response never overwrites a newer sprint's cards. */
  private loadSeq = 0;

  private async load(projectId: string, sprintId: string): Promise<void> {
    const seq = ++this.loadSeq;
    try {
      const [inSprint, epics] = await Promise.all([
        this.rpc.issue.listIssues({ projectId, sprintId }),
        this.rpc.issue.listIssues({ projectId, type: IssueType.EPIC }),
      ]);
      if (seq !== this.loadSeq) return;
      this.issues.set(inSprint.issues);
      this.epics.set(epics.issues);
      this.error.set('');
    } catch (e) {
      if (seq === this.loadSeq) this.error.set(errorMessage(e));
    }
  }

  private reload(): Promise<void> {
    const s = this.sprint();
    const p = this.store.current();
    return s && p ? this.load(p.id, s.id) : Promise.resolve();
  }

  protected async drop(ev: CdkDragDrop<string>): Promise<void> {
    const issue = ev.item.data as Issue;
    const statusId = ev.container.data;
    // Ranks of the target column as displayed, minus the dragged card.
    const ranks = (this.columns().get(statusId) ?? []).filter((i) => i.id !== issue.id).map((i) => i.rank);
    const rank = rankAt(ranks, ev.currentIndex);
    if (statusId === issue.statusId && rank === issue.rank) return;

    const before = this.issues();
    const seq = this.loadSeq;
    this.issues.set(before.map((i) => (i.id === issue.id ? ({ ...i, statusId, rank } as Issue) : i))); // optimistic
    try {
      await this.rpc.issue.moveIssue({ id: issue.id, statusId, rank });
      this.error.set('');
    } catch (e) {
      // If a reload landed meanwhile, the list is already server-fresh; restoring the old snapshot would clobber it.
      if (seq === this.loadSeq) this.issues.set(before);
      this.error.set(errorMessage(e));
    }
  }

  protected async open(i: Issue): Promise<void> {
    if (await this.dialogs.open(i.id)) await this.reload();
  }

  protected async create(): Promise<void> {
    if (await this.dialogs.create({ sprintId: this.sprint()?.id })) await this.reload();
  }
}
