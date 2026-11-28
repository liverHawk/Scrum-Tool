import { Component, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';
import { ProjectStore } from '../../core/project.store';
import { TPipe } from '../../core/i18n';

/**
 * Parent of the routes that need a current project (Board, Backlog, …). Screens
 * that don't (Settings, Scrum guide) sit beside it, so they render with no project.
 */
@Component({
  selector: 'app-project-gate',
  imports: [RouterOutlet, TPipe],
  template: `
    @if (store.current()) { <router-outlet /> }
    @else if (store.loadError(); as e) { <div class="page"><p class="error-text" role="alert">{{ e }}</p></div> }
    @else if (store.ready()) { <div class="page"><p class="muted">{{ 'No projects yet. Create one under Settings.' | t }}</p></div> }
  `,
})
export class ProjectGate {
  protected readonly store = inject(ProjectStore);
}
