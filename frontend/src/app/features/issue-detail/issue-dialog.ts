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
  styleUrl: './issue-dialog.css',
  templateUrl: './issue-dialog.html',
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
