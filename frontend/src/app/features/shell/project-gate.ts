import { Component, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';
import { ProjectStore } from '../../core/project.store';
import { TPipe } from '../../core/i18n';

/**
 * Parent of the routes that need a current project. The Scrum guide sits beside it,
 * so it renders before the first project exists.
 */
@Component({
  selector: 'app-project-gate',
  imports: [RouterOutlet, TPipe],
  template: `
    @if (store.current()) { <router-outlet /> }
    @else if (!store.loading()) {
      <div class="page"><p class="muted">{{ 'No projects yet. Create one under Settings.' | t }}</p></div>
    }
  `,
})
export class ProjectGate {
  protected readonly store = inject(ProjectStore);
}
