import { Component, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MAT_DIALOG_DATA, MatDialogRef } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { Sprint, SprintStatus } from '../../../gen/jira/v1/common_pb';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { I18n, TPipe } from '../../core/i18n';

export type SprintDialogData =
  | { mode: 'create' }
  | { mode: 'edit' | 'start'; sprint: Sprint }
  | { mode: 'complete'; sprint: Sprint; unfinished: number };

const iso = (d: Date) => d.toISOString().slice(0, 10);

/** One dialog for creating, editing, starting and completing a sprint. */
@Component({
  selector: 'app-sprint-dialog',
  imports: [FormsModule, MatIconModule, TPipe],
  template: `
    <div class="dlg-hd"><h2>{{ heading() }}</h2>
      <button class="icon-btn" (click)="ref.close()" [attr.aria-label]="'Close' | t"><mat-icon>close</mat-icon></button></div>
    <div class="dlg-body">
      @if (data.mode === 'complete') {
        <p>{{ '{n} unfinished issue(s) will be moved. Where should they go?' | t: { n: data.unfinished } }}</p>
        <label class="flabel" for="sd-target">{{ 'Move unfinished issues to' | t }}</label>
        <span class="sel"><select id="sd-target" [(ngModel)]="target">
          <option value="">{{ 'Backlog' | t }}</option>
          @for (s of planned(); track s.id) { <option [value]="s.id">{{ s.name }} ({{ 'Planned' | t }})</option> }
        </select><mat-icon>expand_more</mat-icon></span>
      } @else {
        <div class="dlg-grid">
          <div class="full"><label class="flabel" for="sd-name">{{ 'Name' | t }}</label><input id="sd-name" class="input" [(ngModel)]="name" /></div>
          <div class="full"><label class="flabel" for="sd-goal">{{ 'Goal' | t }}</label><textarea id="sd-goal" class="input" rows="2" [(ngModel)]="goal"></textarea></div>
          <div><label class="flabel" for="sd-start">{{ 'Start date' | t }}</label><input id="sd-start" class="input" type="date" [(ngModel)]="start" /></div>
          <div><label class="flabel" for="sd-end">{{ 'End date' | t }}</label><input id="sd-end" class="input" type="date" [(ngModel)]="end" /></div>
        </div>
      }
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      <div class="dlg-ft">
        <button class="btn text sm-dlg" type="button" (click)="ref.close()">{{ 'Cancel' | t }}</button>
        <button class="btn sm-dlg" (click)="save()" [disabled]="busy() || (data.mode !== 'complete' && data.mode !== 'start' && !name.trim())">{{ action() }}</button>
      </div>
    </div>
  `,
})
export class SprintDialog {
  protected readonly data = inject<SprintDialogData>(MAT_DIALOG_DATA);
  protected readonly ref = inject<MatDialogRef<SprintDialog, boolean>>(MatDialogRef);
  private readonly rpc = inject(Rpc);
  private readonly store = inject(ProjectStore);

  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly planned = computed(() =>
    this.store.sprints().filter((s) => s.status === SprintStatus.FUTURE && (this.data.mode !== 'complete' || s.id !== this.data.sprint.id)));

  private readonly existing = this.data.mode === 'create' ? null : this.data.sprint;
  protected name = this.existing?.name ?? `Sprint ${this.store.sprints().length + 1}`;
  protected goal = this.existing?.goal ?? '';
  protected start = this.existing?.startDate || (this.data.mode === 'start' ? iso(new Date()) : '');
  protected end = this.existing?.endDate || (this.data.mode === 'start' ? iso(new Date(Date.now() + 13 * 864e5)) : '');
  protected target = '';

  private readonly i18n = inject(I18n);
  private readonly titleKey = ({ create: 'Create sprint', edit: 'Edit sprint', start: 'Start sprint', complete: 'Complete sprint' })[this.data.mode];
  protected readonly action = computed(() => this.i18n.t(this.titleKey));
  /** "Complete Sprint 3" in the header; the button keeps the plain action name. */
  protected readonly heading = computed(() =>
    this.data.mode === 'complete' ? this.i18n.t('Complete {name}', { name: this.data.sprint.name }) : this.action());

  protected async save(): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    const d = this.data;
    try {
      const projectId = this.store.current()!.id;
      if (d.mode === 'create') await this.rpc.sprint.createSprint({ projectId, name: this.name, goal: this.goal, startDate: this.start, endDate: this.end });
      else if (d.mode === 'edit') await this.rpc.sprint.updateSprint({ id: d.sprint.id, name: this.name, goal: this.goal, startDate: this.start, endDate: this.end });
      else if (d.mode === 'start') await this.rpc.sprint.startSprint({ id: d.sprint.id, goal: this.goal, startDate: this.start, endDate: this.end });
      else await this.rpc.sprint.completeSprint({ id: d.sprint.id, moveUnfinishedToSprintId: this.target });
      await this.store.refresh();
      this.ref.close(true);
    } catch (e) {
      this.error.set(errorMessage(e));
      this.busy.set(false);
    }
  }
}
