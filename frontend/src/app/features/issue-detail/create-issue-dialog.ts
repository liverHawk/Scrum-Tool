import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MAT_DIALOG_DATA, MatDialogRef } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { IssuePriority, IssueType } from '../../../gen/jira/v1/common_pb';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { FIBONACCI, ISSUE_TYPES, PRIORITIES, PRIORITY_META, TYPE_META } from '../../core/ui';
import { TPipe } from '../../core/i18n';

@Component({
  selector: 'app-create-issue-dialog',
  imports: [FormsModule, MatIconModule, TPipe],
  template: `
    <div class="dlg-hd"><h2>{{ 'Create issue' | t }}</h2>
      <button class="icon-btn" (click)="ref.close()" [attr.aria-label]="'Close' | t"><mat-icon>close</mat-icon></button></div>
    <div class="dlg-body">
      <form id="f" class="dlg-grid" (ngSubmit)="save()">
        <div class="full"><label class="flabel" for="c-title">{{ 'Title' | t }}</label>
          <input id="c-title" class="input" name="title" [placeholder]="'Short summary of the work' | t" [(ngModel)]="title" required cdkFocusInitial /></div>
        <div><label class="flabel" for="c-type">{{ 'Type' | t }}</label>
          <span class="sel"><select id="c-type" name="type" [(ngModel)]="type">
            @for (t of types; track t) { <option [ngValue]="t">{{ typeMeta[t].label | t }}</option> }
          </select><mat-icon>expand_more</mat-icon></span></div>
        <div><label class="flabel" for="c-prio">{{ 'Priority' | t }}</label>
          <span class="sel"><select id="c-prio" name="prio" [(ngModel)]="priority">
            @for (p of priorities; track p) { <option [ngValue]="p">{{ prioMeta[p].label | t }}</option> }
          </select><mat-icon>expand_more</mat-icon></span></div>
        <div><label class="flabel" for="c-pts">{{ 'Story points' | t }}</label>
          <span class="sel"><select id="c-pts" name="pts" [(ngModel)]="points">
            @for (n of fib; track n) { <option [ngValue]="n">{{ n }}</option> }
          </select><mat-icon>expand_more</mat-icon></span></div>
        <div><label class="flabel" for="c-spr">{{ 'Sprint' | t }}</label>
          <span class="sel"><select id="c-spr" name="sprint" [(ngModel)]="sprintId">
            <option value="">{{ 'Backlog' | t }}</option>
            @for (s of openSprints(); track s.id) { <option [value]="s.id">{{ s.name }}{{ s.status === 2 ? ' (' + ('Active' | t) + ')' : '' }}</option> }
          </select><mat-icon>expand_more</mat-icon></span></div>
        <div class="full"><label class="flabel" for="c-desc">{{ 'Description (Markdown)' | t }}</label>
          <textarea id="c-desc" class="input" name="desc" rows="4" [placeholder]="'Acceptance criteria, context, or links (Markdown supported)…' | t" [(ngModel)]="description"></textarea></div>
      </form>
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      <div class="dlg-ft">
        <button class="btn text sm-dlg" type="button" (click)="ref.close()">{{ 'Cancel' | t }}</button>
        <button class="btn sm-dlg" type="submit" form="f" [disabled]="busy() || !title.trim()">{{ 'Create' | t }}</button>
      </div>
    </div>
  `,
})
export class CreateIssueDialog {
  private readonly rpc = inject(Rpc);
  private readonly store = inject(ProjectStore);
  protected readonly ref = inject<MatDialogRef<CreateIssueDialog, boolean>>(MatDialogRef);
  private readonly init = inject<{ type?: number; sprintId?: string; statusId?: string; epicId?: string }>(MAT_DIALOG_DATA);

  protected readonly types = ISSUE_TYPES.filter((t) => t !== IssueType.SUBTASK);
  protected readonly priorities = PRIORITIES;
  protected readonly fib = FIBONACCI;
  protected readonly typeMeta = TYPE_META;
  protected readonly prioMeta = PRIORITY_META;
  protected readonly openSprints = () => this.store.sprints().filter((s) => s.status !== 3);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected title = '';
  protected description = '';
  protected type: number = this.init.type ?? IssueType.STORY;
  protected priority: number = IssuePriority.MEDIUM;
  protected points = 0;
  protected sprintId = this.init.sprintId ?? '';

  protected async save(): Promise<void> {
    const project = this.store.current();
    if (!project || !this.title.trim()) return;
    this.busy.set(true);
    try {
      await this.rpc.issue.createIssue({
        projectId: project.id, title: this.title, description: this.description, type: this.type,
        priority: this.priority, storyPoints: this.points, sprintId: this.sprintId,
        statusId: this.init.statusId ?? '', epicId: this.init.epicId ?? '',
      });
      this.ref.close(true);
    } catch (e) {
      this.error.set(errorMessage(e));
      this.busy.set(false);
    }
  }
}
