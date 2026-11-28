import { Component, computed, inject, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { MAT_DIALOG_DATA, MatDialogRef } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { MatMenuModule } from '@angular/material/menu';
import {
  Comment, Issue, IssueHistory, IssueLink, IssueType, LinkType, StatusCategory, SuggestedSubtask,
} from '../../../gen/jira/v1/jira_pb';
import { AuthStore } from '../../core/auth.store';
import { renderMarkdown } from '../../core/markdown';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { FIBONACCI, ISSUE_TYPES, PRIORITIES, PRIORITY_META, TYPE_META } from '../../core/ui';

const LINK_LABEL: Record<number, string> = {
  [LinkType.BLOCKS]: 'blocks',
  [LinkType.BLOCKED_BY]: 'is blocked by',
  [LinkType.RELATES_TO]: 'relates to',
  [LinkType.DUPLICATES]: 'duplicates',
};

@Component({
  selector: 'app-issue-dialog',
  imports: [DatePipe, FormsModule, MatIconModule, MatMenuModule],
  styles: `
    :host { display: flex; flex-direction: column; max-height: 92vh; font: 400 14px/20px Roboto, sans-serif; }
    mat-icon { font-size: 20px; width: 20px; height: 20px; flex: none; }
    button { font-family: inherit; color: inherit; cursor: pointer; }
    .hd { display: flex; align-items: center; gap: 12px; height: 64px; flex: none; padding: 0 24px 0 24px; box-sizing: border-box;
      background: var(--mat-sys-surface-container-low); border-bottom: 1px solid var(--mat-sys-outline-variant); font: 500 14px/20px Roboto, sans-serif; letter-spacing: .1px; }
    .hd mat-icon.t { font-size: 18px; width: 18px; height: 18px; }
    .cols { display: grid; grid-template-columns: minmax(0, 1fr) 260px; min-height: 0; flex: 1; }
    @media (max-width: 720px) { .cols { grid-template-columns: 1fr; overflow: auto; } }
    .main { padding: 24px; overflow: auto; min-width: 0; }
    .side { padding: 20px; overflow: auto; border-left: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container-lowest); }

    .title-input { width: 100%; box-sizing: border-box; margin: 8px 0 24px; padding: 4px 0; font: 600 24px/32px Roboto, sans-serif; background: transparent; color: inherit;
      border: 1px solid transparent; border-radius: 6px; }
    .title-input:hover, .title-input:focus { border-color: var(--mat-sys-outline-variant); padding-left: 8px; }
    h3 { display: flex; align-items: center; gap: 8px; margin: 28px 0 10px; font: 600 15px/20px Roboto, sans-serif; }
    h3:first-of-type { margin-top: 0; }
    .grow { flex: 1; }
    .md { overflow-wrap: anywhere; } .md :first-child { margin-top: 0; } .md :last-child { margin-bottom: 0; }
    .md code { padding: 1px 6px; border-radius: 4px; background: var(--mat-sys-surface-container-high); font: 12px/16px ui-monospace, monospace; }

    .desc { padding: 14px 14px; }
    textarea, .field input, .add input { box-sizing: border-box; width: 100%; padding: 8px 12px; border: 1px solid var(--mat-sys-outline-variant); border-radius: 8px;
      background: var(--mat-sys-surface-container-lowest); color: inherit; font: 400 14px/20px Roboto, sans-serif; }
    textarea { resize: vertical; display: block; }
    textarea:focus-visible, input:focus-visible, select:focus-visible { outline: 2px solid var(--mat-sys-primary); outline-offset: -1px; }


    .sub { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 12px; margin-bottom: 8px; }
    .sub.done { background: var(--mat-sys-surface-container-low); }
    .sub.done .t { text-decoration: line-through; color: var(--mat-sys-on-surface-variant); }
    .sub input[type=checkbox] { width: 18px; height: 18px; margin: 0; accent-color: var(--mat-sys-primary); }
    .add { display: flex; gap: 8px; margin-bottom: 12px; }
    .add input { height: 40px; flex: 1; }
    .add select { height: 40px; }
    .suggest { padding: 12px; margin-bottom: 8px; border: 1px solid color-mix(in srgb, var(--mat-sys-primary) 25%, var(--mat-sys-outline-variant));
      border-radius: 8px; background: color-mix(in srgb, var(--mat-sys-primary) 6%, transparent); }
    .suggest .lbl { display: flex; align-items: center; gap: 6px; margin-bottom: 8px; color: var(--mat-sys-primary); font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .suggest .lbl mat-icon { font-size: 14px; width: 14px; height: 14px; }
    .sug { display: flex; align-items: center; gap: 8px; padding: 8px 10px; margin-bottom: 6px; font: 400 12px/16px Roboto, sans-serif; }
    .sug:last-child { margin-bottom: 0; }

    .link { display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 6px 12px; margin-bottom: 8px; border-radius: 8px;
      border: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container-low); font: 400 13px/18px Roboto, sans-serif; }
    .link .rel { padding: 1px 8px; border-radius: 4px; background: var(--mat-sys-surface-container-highest); color: var(--mat-sys-on-surface-variant); font: 500 11px/16px Roboto, sans-serif; white-space: nowrap; }
    .link .k { font-weight: 500; white-space: nowrap; }
    .link .ti { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .icon-btn { width: 24px; height: 24px; }
    .icon-btn mat-icon { font-size: 18px; width: 18px; height: 18px; }

    .add .sel { width: 120px; flex: none; } .add .sel select { height: 40px; }
    .add .sel mat-icon { top: 11px; }

    .comment { display: flex; gap: 10px; margin-bottom: 12px; }
    .comment .avatar { width: 28px; height: 28px; margin-top: 2px; }
    .bubble { flex: 1; min-width: 0; padding: 8px 12px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container-low); }
    .bubble .who { display: flex; align-items: center; gap: 8px; font: 500 12px/16px Roboto, sans-serif; }
    .bubble .who .muted { font-weight: 400; }
    .btn-row { display: flex; justify-content: flex-end; margin-top: 8px; }
    .btn-row .btn { height: 32px; padding: 0 14px; font-size: 12px; }
    .history { margin-top: 28px; padding-top: 12px; border-top: 1px solid var(--mat-sys-outline-variant); font: 400 12px/20px Roboto, sans-serif; }
    .history b { display: block; font-weight: 500; margin-bottom: 2px; }

    .field { margin-bottom: 16px; }
    .field > label, .field > .lh { display: flex; align-items: center; justify-content: space-between; margin-bottom: 6px; font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px; color: var(--mat-sys-on-surface-variant); }
    .hint { padding: 10px; margin-top: 8px; font: 400 12px/16px Roboto, sans-serif; }
    .hint .btn { height: 24px; padding: 0 12px; margin-top: 8px; font-size: 11px; }
    .labels { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; padding: 8px; }
    .labels .tag { display: inline-flex; align-items: center; gap: 4px; padding: 2px 4px 2px 8px; border-radius: 4px; font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px; }
    .labels .tag .dot { width: 6px; height: 6px; border-radius: 50%; }
    .labels .tag button { display: grid; place-items: center; width: 14px; height: 14px; padding: 0; border: 0; background: none; }
    .labels .tag button mat-icon { font-size: 12px; width: 12px; height: 12px; }
    .labels .addl { flex-basis: 100%; padding: 0 2px; border: 0; background: none; color: var(--mat-sys-primary); text-align: left; font: 500 12px/16px Roboto, sans-serif; }
    .dates { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-bottom: 0; }
    .dates > div { min-width: 0; }
    .dates .field { display: block; margin: 0; }
    .dates input { height: 36px; min-width: 0; padding: 0 6px; font-size: 11px; }
  `,
  template: `
    @if (data(); as d) {
      <div class="hd">
        <mat-icon class="t" [style.color]="typeMeta[d.issue!.type].color">{{ typeMeta[d.issue!.type].icon }}</mat-icon>
        <span>{{ d.issue!.key }}</span>
        <span class="grow"></span>
        <button class="icon-btn" (click)="remove()" aria-label="Delete issue"><mat-icon>delete</mat-icon></button>
        <button class="icon-btn" (click)="close()" aria-label="Close"><mat-icon>close</mat-icon></button>
      </div>
      <div class="cols">
        <div class="main">
          @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
          <input class="title-input" [ngModel]="d.issue!.title" (change)="setTitle($any($event.target).value)" aria-label="Title" />

          <h3>Description <span class="grow"></span>
            <span class="seg" role="group" aria-label="Description mode">
              <button [class.on]="!editing()" (click)="editing.set(false)">Preview</button>
              <button [class.on]="editing()" (click)="editing.set(true)">Edit</button>
            </span>
          </h3>
          @if (editing()) {
            <textarea rows="8" [ngModel]="d.issue!.description" (blur)="setDescription($any($event.target).value)" aria-label="Description"></textarea>
          } @else {
            <div class="box desc">
              @if (d.issue!.description) { <div class="md" [innerHTML]="html()"></div> } @else { <span class="muted">No description.</span> }
            </div>
          }

          <h3>Subtasks @if (d.subtasks.length) { <span class="chip">{{ doneCount() }}/{{ d.subtasks.length }} done</span> }
            <span class="grow"></span>
            <button class="ai" (click)="breakdown()" [disabled]="aiBusy()"><mat-icon>auto_awesome</mat-icon>Break down with AI</button>
          </h3>
          @for (s of d.subtasks; track s.id) {
            <div class="box sub" [class.done]="isDone(s)">
              <input type="checkbox" [checked]="isDone(s)" (change)="toggleSubtask(s)" [attr.aria-label]="'Done: ' + s.title" />
              <span class="t">{{ s.title }}</span>
            </div>
          }
          <div class="add">
            <input placeholder="Add a subtask" aria-label="New subtask" [(ngModel)]="newSubtask" (keydown.enter)="addSubtask(newSubtask)" />
            <button class="btn tonal" (click)="addSubtask(newSubtask)" [disabled]="!newSubtask.trim()">Add</button>
          </div>
          @if (suggestions().length) {
            <div class="suggest">
              <div class="lbl"><mat-icon>auto_awesome</mat-icon>AI subtask suggestions</div>
              @for (s of suggestions(); track s.title) {
                <div class="box sug"><span class="grow">{{ s.title }}</span>
                  <button class="btn sm tonal" style="height:24px;padding:0 10px;font-size:11px" (click)="addSuggested(s)">Add</button></div>
              }
            </div>
          }

          <h3>Linked issues</h3>
          @for (l of d.links; track l.id) {
            <div class="link">
              <span class="rel">{{ linkLabel[l.linkType] }}</span>
              <span class="k">{{ l.linkedIssueKey }}</span><span class="ti">{{ l.linkedIssueTitle }}</span>
              <button class="icon-btn" (click)="removeLink(l)" aria-label="Remove link"><mat-icon>close</mat-icon></button>
            </div>
          }
          <div class="add">
            <label class="sel"><select aria-label="Link type" [ngModel]="linkType" (ngModelChange)="linkType = +$event">
              @for (t of linkTypes; track t) { <option [ngValue]="t">{{ linkLabel[t] }}</option> }
            </select><mat-icon>expand_more</mat-icon></label>
            <input placeholder="Search issue key (e.g. DEMO-19)" aria-label="Linked issue" list="link-candidates" [ngModel]="linkQuery()" (ngModelChange)="linkQuery.set($event)" (keydown.enter)="addLink()" />
            <datalist id="link-candidates">
              @for (i of linkCandidates(); track i.id) { <option [value]="i.key">{{ i.title }}</option> }
            </datalist>
            <button class="btn tonal" (click)="addLink()" [disabled]="!linkTarget()">Link</button>
          </div>

          <h3>Comments</h3>
          @for (c of d.comments; track c.id) {
            <div class="comment">
              <span class="avatar">{{ initials(c.authorName) }}</span>
              <div class="bubble">
                <div class="who"><span>{{ c.authorName }}</span><span class="muted">{{ ago(c.createdAt) }}</span>
                  <span class="grow"></span>
                  @if (c.authorId === me()) { <button class="icon-btn" (click)="removeComment(c)" aria-label="Delete comment"><mat-icon>delete_outline</mat-icon></button> }
                </div>
                <div class="md" [innerHTML]="md(c)"></div>
              </div>
            </div>
          }
          <textarea rows="2" placeholder="Add a comment (Markdown supported)…" aria-label="New comment" [(ngModel)]="newComment" style="min-height:58px"></textarea>
          <div class="btn-row"><button class="btn" (click)="addComment()" [disabled]="!newComment.trim()">Comment</button></div>

          <div class="history">
            <b>History</b>
            @for (h of d.history; track h.id) { <div class="muted">{{ h.actorName || 'system' }} {{ describe(h) }} · {{ h.createdAt | date: 'MMM d, HH:mm' }}</div> }
          </div>
        </div>

        <div class="side">
          <div class="field"><label for="f-status">Status</label>
            <span class="sel"><select id="f-status" (change)="update({ statusId: $any($event.target).value })">
              @for (s of store.statuses(); track s.id) { <option [value]="s.id" [selected]="s.id === d.issue!.statusId">{{ s.name }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-type">Type</label>
            <span class="sel"><select id="f-type" (change)="update({ type: +$any($event.target).value })">
              @for (t of types; track t) { <option [value]="t" [selected]="t === d.issue!.type">{{ typeMeta[t].label }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-prio">Priority</label>
            <span class="sel"><select id="f-prio" (change)="update({ priority: +$any($event.target).value })">
              @for (p of priorities; track p) { <option [value]="p" [selected]="p === d.issue!.priority">{{ prioMeta[p].label }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field">
            <div class="lh"><label for="f-pts" style="margin:0">Story points</label>
              <button class="ai pill-s" (click)="estimate()" [disabled]="aiBusy()" title="Suggest story points with AI"><mat-icon>auto_awesome</mat-icon>AI suggest</button></div>
            <span class="sel"><select id="f-pts" (change)="update({ storyPoints: +$any($event.target).value })">
              @for (n of fib; track n) { <option [value]="n" [selected]="n === d.issue!.storyPoints">{{ n }}</option> }
            </select><mat-icon>expand_more</mat-icon></span>
            @if (estimateHint(); as e) {
              <div class="box hint">Suggested: <b>{{ e.points }} pts</b> — {{ e.reasoning }}
                <button class="btn" (click)="update({ storyPoints: e.points }); estimateHint.set(null)">Apply</button></div>
            }
          </div>
          <div class="field"><label for="f-asg">Assignee</label>
            <span class="sel"><select id="f-asg" (change)="update({ assigneeId: $any($event.target).value })">
              <option value="" [selected]="!d.issue!.assigneeId">Unassigned</option>
              @for (u of store.users(); track u.id) { <option [value]="u.id" [selected]="u.id === d.issue!.assigneeId">{{ u.name }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-spr">Sprint</label>
            <span class="sel"><select id="f-spr" (change)="update({ sprintId: $any($event.target).value })">
              <option value="" [selected]="!d.issue!.sprintId">Backlog</option>
              @for (s of store.sprints(); track s.id) {
                <option [value]="s.id" [selected]="s.id === d.issue!.sprintId" [disabled]="s.status === 3 && s.id !== d.issue!.sprintId">{{ s.name }}</option>
              }
            </select><mat-icon>expand_more</mat-icon></span></div>
          @if (d.issue!.type !== epicType) {
            <div class="field"><label for="f-epic">Epic</label>
              <span class="sel"><select id="f-epic" (change)="update({ epicId: $any($event.target).value })">
                <option value="" [selected]="!d.issue!.epicId">None</option>
                @for (e of epics(); track e.id) { <option [value]="e.id" [selected]="e.id === d.issue!.epicId">{{ e.title }}</option> }
              </select><mat-icon>expand_more</mat-icon></span></div>
          }
          <div class="field"><div class="lh">Labels</div>
            <div class="box labels">
              @for (l of d.issue!.labels; track l.id) {
                <span class="tag" [style.background]="tint(l.color)"><span class="dot" [style.background]="l.color"></span>{{ l.name }}
                  <button (click)="setLabels(removeId(l.id))" [attr.aria-label]="'Remove ' + l.name"><mat-icon>close</mat-icon></button></span>
              }
              <button class="addl" [matMenuTriggerFor]="labelMenu" [disabled]="!freeLabels().length">+ Add</button>
              <mat-menu #labelMenu="matMenu">
                @for (l of freeLabels(); track l.id) { <button mat-menu-item (click)="setLabels([...labelIds(), l.id])">{{ l.name }}</button> }
              </mat-menu>
            </div>
          </div>
          <div class="field dates">
            <div><div class="lh">Start date</div><span class="field"><input type="date" aria-label="Start date" [value]="d.issue!.startDate" (change)="update({ startDate: $any($event.target).value })" /></span></div>
            <div><div class="lh">Due date</div><span class="field"><input type="date" aria-label="Due date" [value]="d.issue!.dueDate" (change)="update({ dueDate: $any($event.target).value })" /></span></div>
          </div>
        </div>
      </div>
    } @else {
      <div class="main"><p class="muted">{{ error() || 'Loading…' }}</p></div>
    }
  `,
})
export class IssueDialog {
  private readonly rpc = inject(Rpc);
  private readonly ref = inject<MatDialogRef<IssueDialog, boolean>>(MatDialogRef);
  private readonly input = inject<{ issueId: string }>(MAT_DIALOG_DATA);
  protected readonly store = inject(ProjectStore);
  private readonly auth = inject(AuthStore);

  protected readonly typeMeta = TYPE_META;
  protected readonly prioMeta = PRIORITY_META;
  protected readonly types = ISSUE_TYPES;
  protected readonly priorities = PRIORITIES;
  protected readonly fib = FIBONACCI;
  protected readonly epicType = IssueType.EPIC;
  protected readonly linkLabel = LINK_LABEL;
  protected readonly linkTypes = [LinkType.BLOCKS, LinkType.BLOCKED_BY, LinkType.RELATES_TO, LinkType.DUPLICATES];

  protected readonly data = signal<{ issue?: Issue; subtasks: Issue[]; comments: Comment[]; links: IssueLink[]; history: IssueHistory[] } | null>(null);
  protected readonly epics = signal<Issue[]>([]);
  protected readonly candidates = signal<Issue[]>([]);
  protected readonly error = signal('');
  protected readonly editing = signal(false);
  protected readonly aiBusy = signal(false);
  protected readonly suggestions = signal<SuggestedSubtask[]>([]);
  protected readonly estimateHint = signal<{ points: number; reasoning: string } | null>(null);
  protected readonly html = computed(() => renderMarkdown(this.data()?.issue?.description ?? ''));
  protected readonly labelIds = computed(() => this.data()?.issue?.labels.map((l) => l.id) ?? []);
  protected readonly doneCount = computed(() => this.data()?.subtasks.filter((s) => this.isDone(s)).length ?? 0);
  protected readonly linkCandidates = computed(() => this.candidates().filter((i) => i.id !== this.input.issueId));
  protected readonly me = computed(() => this.auth.user()?.id ?? '');
  private changed = false;

  protected newSubtask = '';
  protected newComment = '';
  protected linkType: number = LinkType.RELATES_TO;
  protected readonly linkQuery = signal('');
  /** The candidate whose key matches what was typed (e.g. DEMO-19). */
  protected readonly linkTarget = computed(() => {
    const q = this.linkQuery().trim().toLowerCase();
    return q ? this.linkCandidates().find((i) => i.key.toLowerCase() === q)?.id ?? '' : '';
  });
  protected readonly freeLabels = computed(() => this.store.labels().filter((l) => !this.labelIds().includes(l.id)));

  constructor() {
    this.ref.backdropClick().subscribe(() => this.close());
    void this.load();
    void this.loadLookups();
  }

  private async load(): Promise<void> {
    try {
      this.data.set(await this.rpc.issue.getIssue({ id: this.input.issueId }));
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  private async loadLookups(): Promise<void> {
    const p = this.store.current();
    if (!p) return;
    try {
      const all = (await this.rpc.issue.listIssues({ projectId: p.id })).issues;
      this.epics.set(all.filter((i) => i.type === IssueType.EPIC));
      this.candidates.set(all);
    } catch {
      /* lookups are optional; the dialog still works without them */
    }
  }

  protected md(c: Comment): string { return renderMarkdown(c.body); }
  protected isDone(i: Issue): boolean { return this.store.statusById().get(i.statusId)?.category === StatusCategory.DONE; }
  protected close(): void { this.ref.close(this.changed); }

  protected describe(h: IssueHistory): string {
    const name = (id: string) => this.store.statusById().get(id)?.name ?? this.store.sprints().find((s) => s.id === id)?.name ?? id;
    const field = h.field.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase());
    switch (h.field) {
      case 'created': return `created ${h.newValue}`;
      case 'status_id': return `moved this issue from ${name(h.oldValue)} to ${name(h.newValue)}`;
      case 'sprint_id': return `moved this issue from ${h.oldValue ? name(h.oldValue) : 'Backlog'} to ${h.newValue ? name(h.newValue) : 'Backlog'}`;
      case 'description': return 'edited the description';
      default: return `updated ${field} from ${h.oldValue || '—'} to ${h.newValue || '—'}`;
    }
  }

  protected initials(name: string): string {
    return name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join('');
  }
  protected tint(color: string): string { return `color-mix(in srgb, ${color} 12%, transparent)`; }
  protected removeId(id: string): string[] { return this.labelIds().filter((x) => x !== id); }

  /** "2 hours ago" style timestamp; older than a week falls back to a date. */
  protected ago(iso: string): string {
    const ms = Date.now() - Date.parse(iso);
    if (isNaN(ms)) return '';
    const mins = Math.floor(ms / 60000);
    const unit = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'} ago`;
    if (mins < 1) return 'just now';
    if (mins < 60) return unit(mins, 'minute');
    if (mins < 1440) return unit(Math.floor(mins / 60), 'hour');
    if (mins < 10080) return unit(Math.floor(mins / 1440), 'day');
    return new Date(iso).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  }

  /** Runs an RPC, reports errors inline, then reloads the dialog's data. */
  private async run(fn: () => Promise<unknown>): Promise<void> {
    this.error.set('');
    try {
      await fn();
      this.changed = true;
      await this.load();
    } catch (e) {
      this.error.set(errorMessage(e));
      await this.load(); // re-sync inputs that already show the rejected value
    }
  }

  protected update(patch: Record<string, unknown>): Promise<void> {
    return this.run(() => this.rpc.issue.updateIssue({ id: this.input.issueId, ...patch }));
  }
  protected setTitle(v: string): Promise<void> { return v.trim() ? this.update({ title: v }) : this.load(); }
  protected setDescription(v: string): Promise<void> {
    return v === this.data()?.issue?.description ? Promise.resolve() : this.update({ description: v });
  }
  protected setLabels(ids: string[]): Promise<void> { return this.update({ labelIds: ids, updateLabels: true }); }

  protected addSubtask(title: string): Promise<void> {
    const p = this.store.current();
    if (!p || !title.trim()) return Promise.resolve();
    this.newSubtask = '';
    return this.run(() => this.rpc.issue.createIssue({
      projectId: p.id, title, type: IssueType.SUBTASK, parentId: this.input.issueId,
      epicId: this.data()?.issue?.epicId ?? '', sprintId: this.data()?.issue?.sprintId ?? '',
    }));
  }

  protected toggleSubtask(s: Issue): Promise<void> {
    const want = this.isDone(s) ? StatusCategory.TODO : StatusCategory.DONE;
    const target = this.store.statuses().find((st) => st.category === want);
    return target ? this.run(() => this.rpc.issue.updateIssue({ id: s.id, statusId: target.id })) : Promise.resolve();
  }

  protected addSuggested(s: SuggestedSubtask): void {
    this.suggestions.update((l) => l.filter((x) => x !== s));
    void this.run(() => this.rpc.issue.createIssue({
      projectId: this.store.current()!.id, title: s.title, description: s.description, type: IssueType.SUBTASK,
      parentId: this.input.issueId, epicId: this.data()?.issue?.epicId ?? '', sprintId: this.data()?.issue?.sprintId ?? '',
    }));
  }

  protected addComment(): Promise<void> {
    const body = this.newComment;
    this.newComment = '';
    return this.run(() => this.rpc.issue.addComment({ issueId: this.input.issueId, body }));
  }
  protected removeComment(c: Comment): Promise<void> { return this.run(() => this.rpc.issue.deleteComment({ id: c.id })); }

  protected addLink(): Promise<void> {
    const target = this.linkTarget();
    if (!target) return Promise.resolve();
    this.linkQuery.set('');
    return this.run(() => this.rpc.issue.createIssueLink({ sourceIssueId: this.input.issueId, targetIssueId: target, linkType: this.linkType }));
  }
  protected removeLink(l: IssueLink): Promise<void> { return this.run(() => this.rpc.issue.deleteIssueLink({ id: l.id })); }

  protected async remove(): Promise<void> {
    if (!confirm('Delete this issue and its subtasks?')) return;
    try {
      await this.rpc.issue.deleteIssue({ id: this.input.issueId });
      this.ref.close(true);
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected async breakdown(): Promise<void> {
    this.aiBusy.set(true);
    this.error.set('');
    try {
      this.suggestions.set((await this.rpc.ai.breakdownStory({ issueId: this.input.issueId })).subtasks);
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.aiBusy.set(false);
    }
  }

  protected async estimate(): Promise<void> {
    this.aiBusy.set(true);
    this.error.set('');
    try {
      const r = await this.rpc.ai.estimateStoryPoints({ issueId: this.input.issueId });
      this.estimateHint.set({ points: r.suggestedPoints, reasoning: r.reasoning });
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.aiBusy.set(false);
    }
  }
}
