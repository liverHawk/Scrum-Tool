import { Component, computed, inject, input } from '@angular/core';
import { MatIconModule } from '@angular/material/icon';
import { Issue } from '../../../gen/jira/v1/common_pb';
import { TPipe } from '../../core/i18n';
import { ProjectStore } from '../../core/project.store';
import { PRIORITY_META, TYPE_META } from '../../core/ui';

/** Compact issue card used on the board and in backlog rows. */
@Component({
  selector: 'app-issue-card',
  imports: [MatIconModule, TPipe],
  styles: `
    :host { display: block; }
    .card { display: flex; flex-direction: column; gap: 10px; box-sizing: border-box; padding: 13px; cursor: pointer;
      background: var(--mat-sys-surface-container-lowest); border: 1px solid var(--mat-sys-outline-variant); border-radius: 8px; }
    .card.related { background: color-mix(in srgb, var(--mat-sys-tertiary-container) 55%, var(--mat-sys-surface-container-lowest));
      border-color: color-mix(in srgb, var(--mat-sys-tertiary) 45%, transparent); border-left: 4px solid var(--mat-sys-tertiary); }
    .card:hover, .card:focus-visible { border-color: var(--mat-sys-primary); outline: none; }
    .title { margin: 0; font: 500 14px/20px Roboto, sans-serif; overflow-wrap: anywhere; }
    mat-icon { font-size: 16px; width: 16px; height: 16px; flex: none; }
    .tag { display: inline-flex; align-items: center; gap: 4px; max-width: 100%; min-width: 0; box-sizing: border-box; padding: 2px 8px; border-radius: 4px;
      font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px; }
    .rel { align-self: flex-start; background: var(--mat-sys-tertiary-container); color: var(--mat-sys-on-tertiary-container); }
    .tag > span:last-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .epic { align-self: flex-start; background: color-mix(in srgb, #7c3aed 10%, transparent); }
    .epic mat-icon { font-size: 13px; width: 13px; height: 13px; color: #7c3aed; }
    .dot { width: 6px; height: 6px; border-radius: 50%; flex: none; }
    .foot { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding-top: 2px; }
    .left { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; min-width: 0; }
    .ids { display: flex; align-items: center; gap: 6px; white-space: nowrap; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; color: var(--mat-sys-on-surface-variant); }
    .labels { display: flex; flex-wrap: wrap; gap: 4px; }
    .right { display: flex; align-items: center; gap: 8px; flex: none; }
    .sub { display: flex; align-items: center; gap: 2px; font: 500 11px/16px Roboto, sans-serif; letter-spacing: .3px; color: var(--mat-sys-on-surface-variant); }
    .sub mat-icon { font-size: 14px; width: 14px; height: 14px; }

    /* Backlog row variant */
    .card.row { flex-direction: row; align-items: center; gap: 12px; padding: 10px 12px; }
    .row .key { flex: none; min-width: 64px; font: 500 13px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .row .title { flex: 1; min-width: 0; }
    .row .meta { display: flex; align-items: center; gap: 8px; flex: none; }
    .row .epic { max-width: 170px; }
    .row .prio { display: grid; place-items: center; width: 16px; }
  `,
  template: `
    @if (variant() === 'row') {
      <div class="card row" [class.related]="related()" tabindex="0" [attr.aria-label]="issue().key + ' ' + issue().title">
        <mat-icon [style.color]="type().color" [title]="type().label | t">{{ type().icon }}</mat-icon>
        <span class="key">{{ issue().key }}</span>
        <p class="title">{{ issue().title }}</p>
        <div class="meta">
          @if (related()) { <span class="tag rel">{{ 'Related' | t }}</span> }
          @if (epic(); as e) {
            <span class="tag epic" [title]="e.title"><mat-icon>bolt</mat-icon><span>{{ e.title }}</span></span>
          }
          @for (l of issue().labels; track l.id) {
            <span class="tag" [style.background]="tint(l.color)"><span class="dot" [style.background]="l.color"></span><span>{{ l.name }}</span></span>
          }
          @if (issue().subtaskCount > 0) {
            <span class="sub"><mat-icon>checklist</mat-icon>{{ issue().subtaskDoneCount }}/{{ issue().subtaskCount }}</span>
          }
          <span class="prio"><mat-icon [style.color]="prio().color" [title]="prio().label | t">{{ prio().icon }}</mat-icon></span>
          <span class="pill">{{ issue().storyPoints }}</span>
          @if (assignee(); as a) { <span class="avatar" [title]="a.name">{{ initials(a.name) }}</span> }
        </div>
      </div>
    } @else {
    <div class="card" [class.related]="related()" tabindex="0" [attr.aria-label]="issue().key + ' ' + issue().title">
      <p class="title">{{ issue().title }}</p>
      @if (related()) { <span class="tag rel">{{ 'Related' | t }}</span> }
      @if (epic(); as e) {
        <span class="tag epic" [title]="e.title"><mat-icon>bolt</mat-icon><span>{{ e.title }}</span></span>
      }
      <div class="foot">
        <div class="left">
          <span class="ids">
            <mat-icon [style.color]="type().color" [title]="type().label | t">{{ type().icon }}</mat-icon>
            {{ issue().key }}
            <mat-icon [style.color]="prio().color" [title]="prio().label | t">{{ prio().icon }}</mat-icon>
          </span>
          @if (issue().labels.length) {
            <span class="labels">
              @for (l of issue().labels; track l.id) {
                <span class="tag" [style.background]="tint(l.color)"><span class="dot" [style.background]="l.color"></span><span>{{ l.name }}</span></span>
              }
            </span>
          }
        </div>
        <div class="right">
          @if (issue().subtaskCount > 0) {
            <span class="sub"><mat-icon>checklist</mat-icon>{{ issue().subtaskDoneCount }}/{{ issue().subtaskCount }}</span>
          }
          @if (issue().storyPoints > 0) { <span class="pill">{{ issue().storyPoints }}</span> }
          @if (assignee(); as a) { <span class="avatar" [title]="a.name">{{ initials(a.name) }}</span> }
        </div>
      </div>
    </div>
    }
  `,
})
export class IssueCard {
  readonly issue = input.required<Issue>();
  /** `card` for the board, `row` for backlog lists. */
  readonly variant = input<'card' | 'row'>('card');
  /** Optional lookup so the card can show the parent epic's title. */
  readonly epics = input<Map<string, Issue>>(new Map());
  /** Marks a card that is only here because semantic search found it, not the plain text filter. */
  readonly related = input(false);

  private readonly projects = inject(ProjectStore);
  protected readonly type = computed(() => TYPE_META[this.issue().type]);
  protected readonly prio = computed(() => PRIORITY_META[this.issue().priority]);
  protected readonly assignee = computed(() => this.projects.userById().get(this.issue().assigneeId));
  protected readonly epic = computed(() => this.epics().get(this.issue().epicId));

  protected tint(color: string): string {
    return `color-mix(in srgb, ${color} 12%, transparent)`;
  }
  protected initials(name: string): string {
    return name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join('');
  }
}
