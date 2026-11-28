import { Component, computed, effect, inject, signal } from '@angular/core';
import { Code, ConnectError } from '@connectrpc/connect';
import { FormsModule } from '@angular/forms';
import { MAT_DIALOG_DATA, MatDialogRef } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { MatMenuModule } from '@angular/material/menu';
import { SuggestedSubtask } from '../../../gen/jira/v1/ai_pb';
import { Comment, Issue, IssueHistory, IssueLink, IssueType, LinkType, SprintStatus, StatusCategory } from '../../../gen/jira/v1/common_pb';
import { AuthStore } from '../../core/auth.store';
import { renderMarkdown } from '../../core/markdown';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { FIBONACCI, ISSUE_TYPES, PRIORITIES, PRIORITY_META, TYPE_META } from '../../core/ui';
import { I18n, TPipe } from '../../core/i18n';
import { keepOlderPages } from './keep-pages';

const LINK_LABEL: Record<number, string> = {
  [LinkType.BLOCKS]: 'blocks',
  [LinkType.BLOCKED_BY]: 'is blocked by',
  [LinkType.RELATES_TO]: 'relates to',
  [LinkType.DUPLICATES]: 'duplicates',
};

@Component({
  selector: 'app-issue-dialog',
  imports: [FormsModule, MatIconModule, MatMenuModule, TPipe],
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
    .more { height: 28px; padding: 0 12px; font-size: 12px; margin: 4px 0 8px; }
    .history { margin-top: 28px; padding-top: 12px; border-top: 1px solid var(--mat-sys-outline-variant); font: 400 12px/20px Roboto, sans-serif; }
    .history b { display: block; font-weight: 500; margin-bottom: 2px; }

    .field { margin-bottom: 16px; }
    .field > label, .field > .lh { display: flex; align-items: center; justify-content: space-between; margin-bottom: 6px; font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px; color: var(--mat-sys-on-surface-variant); }
    .hint { padding: 10px; margin-top: 8px; font: 400 12px/16px Roboto, sans-serif; }
    .hint b { margin-left: 4px; }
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
        <button class="icon-btn" (click)="remove()" [attr.aria-label]="'Delete issue' | t"><mat-icon>delete</mat-icon></button>
        <button class="icon-btn" (click)="close()" [attr.aria-label]="'Close' | t"><mat-icon>close</mat-icon></button>
      </div>
      <div class="cols">
        <div class="main">
          @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
          <input class="title-input" [ngModel]="d.issue!.title" (change)="setTitle($any($event.target).value)" [attr.aria-label]="'Title' | t" />

          <h3>{{ 'Description' | t }}<span class="grow"></span>
            <span class="seg" role="group" [attr.aria-label]="'Description mode' | t">
              <button [class.on]="!editing()" (click)="editing.set(false)">{{ 'Preview' | t }}</button>
              <button [class.on]="editing()" (click)="editing.set(true)">{{ 'Edit' | t }}</button>
            </span>
          </h3>
          @if (editing()) {
            <textarea rows="8" [ngModel]="d.issue!.description" (blur)="setDescription($any($event.target).value)" [attr.aria-label]="'Description' | t"></textarea>
          } @else {
            <div class="box desc">
              @if (d.issue!.description) { <div class="md" [innerHTML]="html()"></div> } @else { <span class="muted">{{ 'No description.' | t }}</span> }
            </div>
          }

          <!-- Epics and sub-tasks can't take sub-tasks, but older data may still have some: list those, offer no adding. -->
          @if (canHaveSubtasks() || d.subtasks.length) {
          <h3>{{ 'Subtasks' | t }} @if (d.subtasks.length) { <span class="chip">{{ '{done}/{total} done' | t: { done: doneCount(), total: d.subtasks.length } }}</span> }
            <span class="grow"></span>
            @if (canHaveSubtasks()) { <button class="ai" (click)="breakdown()" [disabled]="aiBusy()"><mat-icon>auto_awesome</mat-icon>{{ 'Break down with AI' | t }}</button> }
          </h3>
          @for (s of d.subtasks; track s.id) {
            <div class="box sub" [class.done]="isDone(s)">
              <input type="checkbox" [checked]="isDone(s)" (change)="toggleSubtask(s)" [attr.aria-label]="'Done: {title}' | t: { title: s.title }" />
              <span class="t">{{ s.title }}</span>
            </div>
          }
          @if (canHaveSubtasks()) {
          <div class="add">
            <input [placeholder]="'Add a subtask' | t" [attr.aria-label]="'New subtask' | t" [(ngModel)]="newSubtask" (keydown.enter)="addSubtask(newSubtask)" />
            <button class="btn tonal" (click)="addSubtask(newSubtask)" [disabled]="!newSubtask.trim()">{{ 'Add' | t }}</button>
          </div>
          }
          @if (suggestions().length) {
            <div class="suggest">
              <div class="lbl"><mat-icon>auto_awesome</mat-icon>{{ 'AI subtask suggestions' | t }}</div>
              @for (s of suggestions(); track s.title) {
                <div class="box sug"><span class="grow">{{ s.title }}</span>
                  <button class="btn sm tonal" style="height:24px;padding:0 10px;font-size:11px" (click)="addSuggested(s)">{{ 'Add' | t }}</button></div>
              }
            </div>
          }
          }

          <h3>{{ 'Linked issues' | t }}</h3>
          @for (l of d.links; track l.id) {
            <div class="link">
              <span class="rel">{{ linkLabel[l.linkType] | t }}</span>
              <span class="k">{{ l.linkedIssueKey }}</span><span class="ti">{{ l.linkedIssueTitle }}</span>
              <button class="icon-btn" (click)="removeLink(l)" [attr.aria-label]="'Remove link' | t"><mat-icon>close</mat-icon></button>
            </div>
          }
          <div class="add">
            <label class="sel"><select [attr.aria-label]="'Link type' | t" [ngModel]="linkType" (ngModelChange)="linkType = +$event">
              @for (t of linkTypes; track t) { <option [ngValue]="t">{{ linkLabel[t] | t }}</option> }
            </select><mat-icon>expand_more</mat-icon></label>
            <input [placeholder]="'Search issue key (e.g. DEMO-19)' | t" [attr.aria-label]="'Linked issue' | t" list="link-candidates" (focus)="linkActive.set(true)" [ngModel]="linkQuery()" (ngModelChange)="linkQuery.set($event)" (keydown.enter)="addLink()" />
            <datalist id="link-candidates">
              @for (i of linkCandidates(); track i.id) { <option [value]="i.key">{{ i.title }}</option> }
            </datalist>
            <button class="btn tonal" (click)="addLink()" [disabled]="!linkQuery().trim()">{{ 'Link' | t }}</button>
          </div>

          <h3>{{ 'Comments' | t }}</h3>
          @if (d.commentsPageToken) {
            <button class="btn tonal more" (click)="olderComments()" [disabled]="paging()">{{ 'Show older comments' | t }}</button>
          }
          @for (c of d.comments; track c.id) {
            <div class="comment">
              <span class="avatar">{{ initials(c.authorName) }}</span>
              <div class="bubble">
                <div class="who"><span>{{ c.authorName }}</span><span class="muted">{{ i18n.ago(c.createdAt) }}</span>
                  <span class="grow"></span>
                  @if (c.authorId === me()) { <button class="icon-btn" (click)="removeComment(c)" [attr.aria-label]="'Delete comment' | t"><mat-icon>delete_outline</mat-icon></button> }
                </div>
                <div class="md" [innerHTML]="md(c)"></div>
              </div>
            </div>
          }
          <textarea rows="2" [placeholder]="'Add a comment (Markdown supported)…' | t" [attr.aria-label]="'New comment' | t" [(ngModel)]="newComment" style="min-height:58px"></textarea>
          <div class="btn-row"><button class="btn" (click)="addComment()" [disabled]="!newComment.trim()">{{ 'Comment' | t }}</button></div>

          <div class="history">
            <b>{{ 'History' | t }}</b>
            @for (h of d.history; track h.id) { <div class="muted">{{ h.actorName || ('system' | t) }} {{ describe(h) }} · {{ i18n.shortDate(h.createdAt, true) }}</div> }
            @if (d.historyPageToken) {
              <button class="btn tonal more" (click)="moreHistory()" [disabled]="paging()">{{ 'Show more history' | t }}</button>
            }
          </div>
        </div>

        <div class="side">
          <div class="field"><label for="f-status">{{ 'Status' | t }}</label>
            <span class="sel"><select id="f-status" (change)="update({ statusId: $any($event.target).value })">
              @for (s of store.statuses(); track s.id) { <option [value]="s.id" [selected]="s.id === d.issue!.statusId">{{ s.name | t }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-type">{{ 'Type' | t }}</label>
            <span class="sel"><select id="f-type" (change)="update({ type: +$any($event.target).value })">
              <!-- Sub-task needs a parent, so only an existing sub-task offers it (picking another type detaches it). -->
              @for (t of types; track t) { @if (t !== subtaskType || d.issue!.type === subtaskType) { <option [value]="t" [selected]="t === d.issue!.type">{{ typeMeta[t].label | t }}</option> } }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-prio">{{ 'Priority' | t }}</label>
            <span class="sel"><select id="f-prio" (change)="update({ priority: +$any($event.target).value })">
              @for (p of priorities; track p) { <option [value]="p" [selected]="p === d.issue!.priority">{{ prioMeta[p].label | t }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field">
            <div class="lh"><label for="f-pts" style="margin:0">{{ 'Story points' | t }}</label>
              <button class="ai pill-s" (click)="estimate()" [disabled]="aiBusy()" [attr.title]="'Suggest story points with AI' | t"><mat-icon>auto_awesome</mat-icon>{{ 'AI suggest' | t }}</button></div>
            <span class="sel"><select id="f-pts" (change)="update({ storyPoints: +$any($event.target).value })">
              @for (n of fib; track n) { <option [value]="n" [selected]="n === d.issue!.storyPoints">{{ n }}</option> }
            </select><mat-icon>expand_more</mat-icon></span>
            @if (estimateHint(); as e) {
              <div class="box hint">{{ 'Suggested:' | t }}<b>{{ '{n} pts' | t: { n: e.points } }}</b> — {{ e.reasoning }}
                <button class="btn" (click)="update({ storyPoints: e.points }); estimateHint.set(null)">{{ 'Apply' | t }}</button></div>
            }
          </div>
          <div class="field"><label for="f-asg">{{ 'Assignee' | t }}</label>
            <span class="sel"><select id="f-asg" (change)="update({ assigneeId: $any($event.target).value })">
              <option value="" [selected]="!d.issue!.assigneeId">{{ 'Unassigned' | t }}</option>
              @for (u of store.users(); track u.id) { <option [value]="u.id" [selected]="u.id === d.issue!.assigneeId">{{ u.name }}</option> }
            </select><mat-icon>expand_more</mat-icon></span></div>
          <div class="field"><label for="f-spr">{{ 'Sprint' | t }}</label>
            <span class="sel"><select id="f-spr" (change)="update({ sprintId: $any($event.target).value })">
              <option value="" [selected]="!d.issue!.sprintId">{{ 'Backlog' | t }}</option>
              @for (s of store.sprints(); track s.id) {
                <option [value]="s.id" [selected]="s.id === d.issue!.sprintId" [disabled]="s.status === 3 && s.id !== d.issue!.sprintId">{{ s.name }}</option>
              }
            </select><mat-icon>expand_more</mat-icon></span></div>
          @if (d.issue!.type !== epicType) {
            <div class="field"><label for="f-epic">{{ 'Epic' | t }}</label>
              <span class="sel"><select id="f-epic" (change)="update({ epicId: $any($event.target).value })">
                <option value="" [selected]="!d.issue!.epicId">{{ 'None' | t }}</option>
                @for (e of epics(); track e.id) { <option [value]="e.id" [selected]="e.id === d.issue!.epicId">{{ e.title }}</option> }
              </select><mat-icon>expand_more</mat-icon></span></div>
          }
          <div class="field"><div class="lh">{{ 'Labels' | t }}</div>
            <div class="box labels">
              @for (l of d.issue!.labels; track l.id) {
                <span class="tag" [style.background]="tint(l.color)"><span class="dot" [style.background]="l.color"></span>{{ l.name }}
                  <button (click)="setLabels(removeId(l.id))" [attr.aria-label]="'Remove {name}' | t: { name: l.name }"><mat-icon>close</mat-icon></button></span>
              }
              <button class="addl" [matMenuTriggerFor]="labelMenu" [disabled]="!freeLabels().length">{{ '+ Add' | t }}</button>
              <mat-menu #labelMenu="matMenu">
                @for (l of freeLabels(); track l.id) { <button mat-menu-item (click)="setLabels([...labelIds(), l.id])">{{ l.name }}</button> }
              </mat-menu>
            </div>
          </div>
          <div class="field dates">
            <div><div class="lh">{{ 'Start date' | t }}</div><span class="field"><input type="date" [attr.aria-label]="'Start date' | t" [value]="d.issue!.startDate" (change)="update({ startDate: $any($event.target).value })" /></span></div>
            <div><div class="lh">{{ 'Due date' | t }}</div><span class="field"><input type="date" [attr.aria-label]="'Due date' | t" [value]="d.issue!.dueDate" (change)="update({ dueDate: $any($event.target).value })" /></span></div>
          </div>
        </div>
      </div>
    } @else {
      <div class="main"><p class="muted">{{ error() || ('Loading…' | t) }}</p></div>
    }
  `,
})
export class IssueDialog {
  private readonly rpc = inject(Rpc);
  private readonly ref = inject<MatDialogRef<IssueDialog, boolean>>(MatDialogRef);
  private readonly input = inject<{ issueId: string }>(MAT_DIALOG_DATA);
  protected readonly store = inject(ProjectStore);
  protected readonly i18n = inject(I18n);
  private readonly auth = inject(AuthStore);

  protected readonly typeMeta = TYPE_META;
  protected readonly prioMeta = PRIORITY_META;
  protected readonly types = ISSUE_TYPES;
  protected readonly priorities = PRIORITIES;
  protected readonly fib = FIBONACCI;
  protected readonly epicType = IssueType.EPIC;
  protected readonly subtaskType = IssueType.SUBTASK;
  /** Only Stories, Tasks and Bugs take sub-tasks (the server enforces a one-level tree). */
  protected readonly canHaveSubtasks = computed(() => {
    const t = this.data()?.issue?.type;
    return t !== undefined && t !== IssueType.EPIC && t !== IssueType.SUBTASK;
  });
  protected readonly linkLabel = LINK_LABEL;
  protected readonly linkTypes = [LinkType.BLOCKS, LinkType.BLOCKED_BY, LinkType.RELATES_TO, LinkType.DUPLICATES];

  protected readonly data = signal<{
    issue?: Issue; subtasks: Issue[]; comments: Comment[]; links: IssueLink[]; history: IssueHistory[];
    commentsPageToken: string; historyPageToken: string;
  } | null>(null);
  protected readonly paging = signal(false);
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
  /** Set when the link input first gets focus; candidates aren't fetched before that. */
  protected readonly linkActive = signal(false);
  /** The candidate whose key matches what was typed (e.g. DEMO-19). */
  protected readonly linkTarget = computed(() => {
    const q = this.linkQuery().trim().toLowerCase();
    return q ? this.linkCandidates().find((i) => i.key.toLowerCase() === q)?.id ?? '' : '';
  });
  protected readonly freeLabels = computed(() => this.store.labels().filter((l) => !this.labelIds().includes(l.id)));

  constructor() {
    this.ref.backdropClick().subscribe(() => this.close());
    void this.load();
    void this.loadEpics();
    // Link candidates come from the server as the user types, not from a full issue list per dialog,
    // and only once the link input is used (most dialog opens never link anything).
    let timer: ReturnType<typeof setTimeout> | undefined;
    effect((onCleanup) => {
      const q = this.linkQuery().trim();
      if (!this.linkActive()) return;
      timer = setTimeout(() => void this.loadCandidates(q), q ? 200 : 0);
      onCleanup(() => clearTimeout(timer));
    });
  }

  /** Prepends the next page of older comments (GetIssue only returns the latest ones). */
  protected async olderComments(): Promise<void> {
    const d = this.data();
    if (!d?.commentsPageToken || this.paging()) return;
    this.paging.set(true);
    try {
      const r = await this.rpc.issue.listComments({ issueId: this.input.issueId, pageToken: d.commentsPageToken });
      // A reload (after an edit) replaces data with fresh latest pages; drop this stale page then.
      if (this.data() === d) this.data.set({ ...d, comments: [...r.comments, ...d.comments], commentsPageToken: r.nextPageToken });
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.paging.set(false);
    }
  }

  /** Appends the next page of older history rows. */
  protected async moreHistory(): Promise<void> {
    const d = this.data();
    if (!d?.historyPageToken || this.paging()) return;
    this.paging.set(true);
    try {
      const r = await this.rpc.issue.listIssueHistory({ issueId: this.input.issueId, pageToken: d.historyPageToken });
      if (this.data() === d) this.data.set({ ...d, history: [...d.history, ...r.history], historyPageToken: r.nextPageToken });
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.paging.set(false);
    }
  }

  private async load(): Promise<void> {
    try {
      const fresh = await this.rpc.issue.getIssue({ id: this.input.issueId });
      this.data.set(keepOlderPages(this.data(), fresh));
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  private async loadEpics(): Promise<void> {
    const p = this.store.current();
    if (!p) return;
    try {
      this.epics.set((await this.rpc.issue.listIssues({ projectId: p.id, type: IssueType.EPIC })).issues);
    } catch {
      /* lookups are optional; the dialog still works without them */
    }
  }

  private candidateSeq = 0;

  /** Up to 20 issues matching the typed key or title (an exact key first), or the top of the list when empty. */
  private async loadCandidates(q: string): Promise<void> {
    const p = this.store.current();
    if (!p) return;
    const seq = ++this.candidateSeq;
    try {
      const res = await this.rpc.issue.listIssues({ projectId: p.id, search: q, pageSize: 20 });
      if (seq === this.candidateSeq) this.candidates.set(res.issues);
    } catch {
      /* lookups are optional; the dialog still works without them */
    }
  }

  protected md(c: Comment): string { return renderMarkdown(c.body); }
  protected isDone(i: Issue): boolean { return this.store.statusById().get(i.statusId)?.category === StatusCategory.DONE; }
  protected close(): void { this.ref.close(this.changed); }

  protected describe(h: IssueHistory): string {
    const t = (k: string, p?: Record<string, string | number>) => this.i18n.t(k, p);
    const name = (id: string) => t(this.store.statusById().get(id)?.name ?? this.store.sprints().find((s) => s.id === id)?.name ?? id);
    const field = t(h.field.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase()));
    switch (h.field) {
      case 'created': return t('created {key}', { key: h.newValue });
      case 'status_id': return t('moved this issue from {from} to {to}', { from: name(h.oldValue), to: name(h.newValue) });
      case 'sprint_id':
        return t('moved this issue from {from} to {to}', { from: h.oldValue ? name(h.oldValue) : t('Backlog'), to: h.newValue ? name(h.newValue) : t('Backlog') });
      case 'description': return t('edited the description');
      default: return t('updated {field} from {from} to {to}', { field, from: h.oldValue || '—', to: h.newValue || '—' });
    }
  }

  protected initials(name: string): string {
    return name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join('');
  }
  protected tint(color: string): string { return `color-mix(in srgb, ${color} 12%, transparent)`; }
  protected removeId(id: string): string[] { return this.labelIds().filter((x) => x !== id); }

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

  /** Sub-tasks join the parent's sprint, except a closed one (the server rejects that): then the backlog. */
  private subtaskSprint(): string {
    const id = this.data()?.issue?.sprintId ?? '';
    return this.store.sprints().find((s) => s.id === id)?.status === SprintStatus.CLOSED ? '' : id;
  }

  protected addSubtask(title: string): Promise<void> {
    const p = this.store.current();
    if (!p || !title.trim()) return Promise.resolve();
    this.newSubtask = '';
    return this.run(() => this.rpc.issue.createIssue({
      projectId: p.id, title, type: IssueType.SUBTASK, parentId: this.input.issueId,
      epicId: this.data()?.issue?.epicId ?? '', sprintId: this.subtaskSprint(),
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
      parentId: this.input.issueId, epicId: this.data()?.issue?.epicId ?? '', sprintId: this.subtaskSprint(),
    }));
  }

  protected addComment(): Promise<void> {
    const body = this.newComment;
    this.newComment = '';
    return this.run(() => this.rpc.issue.addComment({ issueId: this.input.issueId, body }));
  }
  protected removeComment(c: Comment): Promise<void> {
    // Drop it locally first: if it sits in an older page that the reload keeps, the reload won't remove it.
    return this.run(async () => {
      try {
        await this.rpc.issue.deleteComment({ id: c.id });
      } catch (e) {
        // Already deleted by someone else (it was still shown from an older page): just drop it.
        if (!(e instanceof ConnectError && e.code === Code.NotFound)) throw e;
      }
      const d = this.data();
      if (d) this.data.set({ ...d, comments: d.comments.filter((x) => x.id !== c.id) });
    });
  }

  protected async addLink(): Promise<void> {
    const typed = this.linkQuery().trim();
    let target = this.linkTarget();
    if (!target && typed) {
      // Candidates load on a debounce, so an Enter right after typing can beat them: look the key up now.
      const p = this.store.current();
      try {
        const res = p ? await this.rpc.issue.listIssues({ projectId: p.id, search: typed, pageSize: 1 }) : undefined;
        const hit = res?.issues.find((i) => i.key.toLowerCase() === typed.toLowerCase());
        if (hit?.id === this.input.issueId) {
          this.error.set(this.i18n.t('An issue cannot link to itself'));
          return;
        }
        target = hit?.id ?? '';
      } catch (e) {
        this.error.set(errorMessage(e));
        return;
      }
      if (!target) {
        this.error.set(this.i18n.t('No issue with key {key}', { key: typed }));
        return;
      }
    }
    if (!target) return;
    this.linkQuery.set('');
    return this.run(() => this.rpc.issue.createIssueLink({ sourceIssueId: this.input.issueId, targetIssueId: target, linkType: this.linkType }));
  }
  protected removeLink(l: IssueLink): Promise<void> { return this.run(() => this.rpc.issue.deleteIssueLink({ id: l.id })); }

  protected async remove(): Promise<void> {
    if (!confirm(this.i18n.t('Delete this issue and its subtasks?'))) return;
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
