import { CdkDragDrop, DragDropModule, moveItemInArray } from '@angular/cdk/drag-drop';
import { Component, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { StatusCategory, WorkflowStatus } from '../../../gen/jira/v1/common_pb';
import { AuthStore } from '../../core/auth.store';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { I18n, TPipe } from '../../core/i18n';

@Component({
  selector: 'app-settings',
  imports: [DragDropModule, FormsModule, MatIconModule, TPipe],
  styles: `
    .wrap { max-width: 760px; }
    section { margin-bottom: 24px; }
    section > .sub { margin: 4px 0 0; }
    h2 + * { margin-top: 16px; }
    h2 + .sub { margin-top: 4px; }
    .fld { margin-bottom: 12px; }
    .actions { display: flex; justify-content: space-between; margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--mat-sys-outline-variant); }
    .actions:has(> :only-child) { justify-content: flex-start; }
    .statuses { margin-top: 16px; }
    .status { display: flex; align-items: center; gap: 12px; padding: 8px 12px 8px 8px; margin-bottom: 8px; background: var(--mat-sys-surface-container-low); }
    .handle { cursor: grab; color: var(--mat-sys-on-surface-variant); font-size: 16px; width: 16px; height: 16px; }
    .status .input { height: 32px; flex: 1; }
    .status .sel { width: 100px; }
    .status .sel select { height: 28px; padding: 0 24px 0 8px; font-size: 11px; letter-spacing: .3px; }
    .status .sel mat-icon { top: 5px; right: 4px; font-size: 16px; width: 16px; height: 16px; }
    input[type='color'] { appearance: none; padding: 0; border: 0; background: none; cursor: pointer; }
    input[type='color']::-webkit-color-swatch-wrapper { padding: 0; }
    input[type='color']::-webkit-color-swatch { border: 0; }
    .status input[type='color'] { width: 18px; height: 18px; flex: none; }
    .status input[type='color']::-webkit-color-swatch { border-radius: 50%; }
    .add { display: flex; gap: 8px; }
    .add .btn { flex: none; }
    .tags { display: flex; flex-wrap: wrap; gap: 8px; margin: 16px 0; }
    .tag { display: inline-flex; align-items: center; gap: 6px; padding: 4px 8px 4px 10px; border-radius: 4px; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .tag button { display: grid; place-items: center; width: 16px; height: 16px; padding: 0; border: 0; background: none; color: inherit; cursor: pointer; }
    .tag button mat-icon { font-size: 14px; width: 14px; height: 14px; }
    .swatch { flex: none; display: grid; place-items: center; width: 40px; height: 40px; border-radius: 8px; border: 1px solid var(--mat-sys-outline-variant); background: var(--mat-sys-surface-container-lowest); }
    .swatch input { width: 26px; height: 26px; }
    .swatch input::-webkit-color-swatch { border-radius: 4px; }
    .new { display: grid; grid-template-columns: 140px minmax(0, 1fr); gap: 16px; margin-bottom: 16px; }
    .cdk-drag-preview { box-shadow: var(--mat-sys-level3); border-radius: 8px; }
    .cdk-drag-placeholder { opacity: .3; }
  `,
  template: `
    <div class="page">
      <div class="page-head">
        <h1>{{ 'Settings' | t }}</h1>
        <p class="muted">{{ 'Configure project metadata, board workflow statuses, labels, or create a new project.' | t }}</p>
      </div>
      <div class="wrap">
        @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
        @if (store.current(); as p) {
          <section class="panel-card" [attr.aria-label]="'Project' | t">
            <h2>{{ 'Project' | t }}</h2>
            <div class="fld"><label class="flabel" for="s-name">{{ 'Name' | t }}</label><input id="s-name" class="input" [(ngModel)]="name" /></div>
            <div class="fld" style="margin:0"><label class="flabel" for="s-desc">{{ 'Description' | t }}</label><textarea id="s-desc" class="input" rows="2" [(ngModel)]="description"></textarea></div>
            <div class="actions">
              <button class="btn" (click)="saveProject()" [disabled]="!name.trim()">{{ 'Save' | t }}</button>
              @if (p.ownerId === auth.user()?.id) { <button class="btn danger" (click)="deleteProject()">{{ 'Delete project' | t }}</button> }
            </div>
          </section>

          <section class="panel-card" [attr.aria-label]="'Workflow statuses' | t">
            <h2>{{ 'Workflow statuses' | t }}</h2>
            <p class="sub">{{ 'Drag rows to reorder columns on the Board.' | t }}</p>
            <div class="statuses" cdkDropList (cdkDropListDropped)="reorder($event)">
              @for (s of store.statuses(); track s.id) {
                <div class="box status" cdkDrag>
                  <mat-icon class="handle" cdkDragHandle [attr.aria-label]="'Drag to reorder' | t">drag_indicator</mat-icon>
                  <input type="color" [value]="s.color" (change)="patch(s, { color: $any($event.target).value })" [attr.aria-label]="'Color of {name}' | t: { name: s.name }" />
                  <input class="input" type="text" [value]="s.name" (change)="patch(s, { name: $any($event.target).value })" [attr.aria-label]="'Name of {name}' | t: { name: s.name }" />
                  <label class="sel"><select [attr.aria-label]="'Category of {name}' | t: { name: s.name }" (change)="patch(s, { category: +$any($event.target).value })">
                    <option [value]="cats.TODO" [selected]="s.category === cats.TODO">{{ 'To do' | t }}</option>
                    <option [value]="cats.IN_PROGRESS" [selected]="s.category === cats.IN_PROGRESS">{{ 'In progress' | t }}</option>
                    <option [value]="cats.DONE" [selected]="s.category === cats.DONE">{{ 'Done' | t }}</option>
                  </select><mat-icon>expand_more</mat-icon></label>
                  <button class="icon-btn" (click)="removeStatus(s)" [disabled]="store.statuses().length <= 1" [attr.aria-label]="'Delete status' | t"><mat-icon>delete</mat-icon></button>
                </div>
              }
            </div>
            <div class="add">
              <input class="input" [placeholder]="'Add status name' | t" [attr.aria-label]="'New status name' | t" [(ngModel)]="newStatus" (keydown.enter)="addStatus()" />
              <button class="btn tonal" (click)="addStatus()" [disabled]="!newStatus.trim()">{{ 'Add status' | t }}</button>
            </div>
          </section>

          <section class="panel-card" [attr.aria-label]="'Labels' | t">
            <h2>{{ 'Labels' | t }}</h2>
            <div class="tags">
              @for (l of store.labels(); track l.id) {
                <span class="tag" [style.background]="tint(l.color)"><span class="dotc" [style.background]="l.color"></span>{{ l.name }}
                  <button (click)="removeLabel(l.id)" [attr.aria-label]="'Delete label {name}' | t: { name: l.name }"><mat-icon>close</mat-icon></button></span>
              } @empty { <span class="muted">{{ 'No labels.' | t }}</span> }
            </div>
            <div class="add">
              <span class="swatch"><input type="color" [(ngModel)]="labelColor" [attr.aria-label]="'Label color' | t" /></span>
              <input class="input" [placeholder]="'Add label name' | t" [attr.aria-label]="'New label name' | t" [(ngModel)]="newLabel" (keydown.enter)="addLabel()" />
              <button class="btn tonal" (click)="addLabel()" [disabled]="!newLabel.trim()">{{ 'Add label' | t }}</button>
            </div>
          </section>
        }

        <section class="panel-card" [attr.aria-label]="'New project' | t">
          <h2>{{ 'New project' | t }}</h2>
          <div class="new">
            <div><label class="flabel" for="np-key">{{ 'KEY' | t }}</label><input id="np-key" class="input" placeholder="APP" maxlength="10" style="text-transform:uppercase" [(ngModel)]="newKey" /></div>
            <div><label class="flabel" for="np-name">{{ 'Project name' | t }}</label><input id="np-name" class="input" placeholder="Mobile Companion" [(ngModel)]="newName" /></div>
          </div>
          <button class="btn" (click)="createProject()" [disabled]="!newKey.trim() || !newName.trim()">{{ 'Create project' | t }}</button>
        </section>
      </div>
    </div>
  `,
})
export class Settings {
  protected readonly store = inject(ProjectStore);
  protected readonly auth = inject(AuthStore);
  private readonly rpc = inject(Rpc);
  private readonly i18n = inject(I18n);

  protected readonly cats = StatusCategory;
  protected tint(color: string): string { return `color-mix(in srgb, ${color} 12%, transparent)`; }
  protected readonly error = signal('');
  protected name = '';
  protected description = '';
  protected newStatus = '';
  protected newLabel = '';
  protected labelColor = '#3b82f6';
  protected newKey = '';
  protected newName = '';

  constructor() {
    effect(() => {
      const p = this.store.current();
      this.name = p?.name ?? '';
      this.description = p?.description ?? '';
    });
  }

  /** Runs a mutation, refreshes shared project data and surfaces errors. */
  private async run(fn: () => Promise<unknown>): Promise<void> {
    this.error.set('');
    try {
      await fn();
    } catch (e) {
      this.error.set(errorMessage(e));
    }
    await this.store.refresh();
  }

  protected saveProject(): Promise<void> {
    const p = this.store.current()!;
    return this.run(async () => {
      const r = await this.rpc.project.updateProject({ id: p.id, name: this.name, description: this.description });
      if (r.project) this.store.projects.update((l) => l.map((x) => (x.id === p.id ? r.project! : x)));
      if (r.project) this.store.current.set(r.project);
    });
  }

  protected async deleteProject(): Promise<void> {
    const p = this.store.current()!;
    if (!confirm(this.i18n.t('Delete project {key} and ALL of its issues, sprints and retro items? This cannot be undone.', { key: p.key }))) return;
    try {
      await this.rpc.project.deleteProject({ id: p.id });
      await this.store.init();
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected async createProject(): Promise<void> {
    try {
      await this.store.createProject(this.newKey.trim().toUpperCase(), this.newName.trim());
      this.newKey = this.newName = '';
      this.error.set('');
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected addStatus(): Promise<void> {
    const name = this.newStatus.trim();
    this.newStatus = '';
    return this.run(() => this.rpc.project.createStatus({ projectId: this.store.current()!.id, name, category: StatusCategory.IN_PROGRESS }));
  }

  protected patch(s: WorkflowStatus, change: Partial<{ name: string; color: string; category: number }>): Promise<void> {
    return this.run(() => this.rpc.project.updateStatus({ id: s.id, name: s.name, category: s.category, color: s.color, ...change }));
  }

  protected reorder(ev: CdkDragDrop<unknown>): Promise<void> {
    const list = [...this.store.statuses()];
    moveItemInArray(list, ev.previousIndex, ev.currentIndex);
    this.store.statuses.set(list); // optimistic; run() reloads the server order afterwards
    return this.run(() => this.rpc.project.reorderStatuses({ projectId: this.store.current()!.id, statusIds: list.map((s) => s.id) }));
  }

  protected removeStatus(s: WorkflowStatus): Promise<void> {
    const fallback = this.store.statuses().find((x) => x.id !== s.id);
    if (!fallback || !confirm(this.i18n.t('Delete "{name}"? Its issues will move to "{to}".', { name: s.name, to: fallback.name }))) return Promise.resolve();
    return this.run(() => this.rpc.project.deleteStatus({ id: s.id, fallbackStatusId: fallback.id }));
  }

  protected addLabel(): Promise<void> {
    const name = this.newLabel.trim();
    this.newLabel = '';
    return this.run(() => this.rpc.project.createLabel({ projectId: this.store.current()!.id, name, color: this.labelColor }));
  }

  protected removeLabel(id: string): Promise<void> {
    return this.run(() => this.rpc.project.deleteLabel({ id }));
  }
}
