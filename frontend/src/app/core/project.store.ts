import { Injectable, computed, effect, inject, signal } from '@angular/core';
import {
  Label,
  Project,
  Sprint,
  SprintStatus,
  User,
  WorkflowStatus,
} from '../../gen/jira/v1/jira_pb';
import { AuthStore } from './auth.store';
import { Rpc, errorMessage } from './rpc.service';

const KEY = 'jira.project';

/** Current project plus the reference data every screen needs (statuses, labels, sprints, users). */
@Injectable({ providedIn: 'root' })
export class ProjectStore {
  private readonly rpc = inject(Rpc);
  private readonly auth = inject(AuthStore);

  readonly projects = signal<Project[]>([]);
  readonly current = signal<Project | null>(null);
  readonly statuses = signal<WorkflowStatus[]>([]);
  readonly labels = signal<Label[]>([]);
  readonly sprints = signal<Sprint[]>([]);
  readonly users = signal<User[]>([]);
  readonly loading = signal(false);
  /** True once the project list has loaded, so an empty list really means "no projects". */
  readonly ready = signal(false);
  /** Set when init() failed; the shell shows it with a retry button. */
  readonly loadError = signal<string | null>(null);
  /** Bumped on every init/reset so a response from a previous session is dropped. */
  private generation = 0;

  readonly activeSprint = computed(() => this.sprints().find((s) => s.status === SprintStatus.ACTIVE) ?? null);
  readonly userById = computed(() => new Map(this.users().map((u) => [u.id, u])));
  readonly statusById = computed(() => new Map(this.statuses().map((s) => [s.id, s])));

  constructor() {
    // Load projects whenever a user signs in; clear everything on sign-out.
    effect(() => {
      // init() records failures in loadError (shown by the shell); this catch only stops an unhandled rejection.
      if (this.auth.loggedIn()) this.init().catch(() => undefined);
      else this.reset();
    });
  }

  private reset(): void {
    this.generation++;
    this.ready.set(false);
    this.loadError.set(null);
    this.projects.set([]);
    this.current.set(null);
    this.statuses.set([]);
    this.labels.set([]);
    this.sprints.set([]);
  }

  async init(): Promise<void> {
    const gen = ++this.generation;
    this.loadError.set(null);
    try {
      await this.load(gen);
    } catch (e) {
      if (gen === this.generation) this.loadError.set(errorMessage(e));
      throw e;
    }
  }

  private async load(gen: number): Promise<void> {
    const [projects, users] = await Promise.all([this.rpc.project.listProjects({}), this.rpc.auth.listUsers({})]);
    if (gen !== this.generation) return;
    this.ready.set(true);
    this.projects.set(projects.projects);
    this.users.set(users.users);
    let saved: string | null = null;
    try {
      saved = localStorage.getItem(KEY);
    } catch {
      /* ignore */
    }
    const pick = projects.projects.find((p) => p.id === saved) ?? projects.projects[0] ?? null;
    await this.select(pick?.id ?? null);
  }

  async select(id: string | null): Promise<void> {
    const project = this.projects().find((p) => p.id === id) ?? null;
    this.current.set(project);
    if (!project) return;
    try {
      localStorage.setItem(KEY, project.id);
    } catch {
      /* ignore */
    }
    await this.refresh();
  }

  /** Reloads statuses, labels and sprints for the current project. */
  async refresh(): Promise<void> {
    const p = this.current();
    if (!p) return;
    this.loading.set(true);
    try {
      const [st, lb, sp] = await Promise.all([
        this.rpc.project.listStatuses({ projectId: p.id }),
        this.rpc.project.listLabels({ projectId: p.id }),
        this.rpc.sprint.listSprints({ projectId: p.id }),
      ]);
      // Guard against a slow response landing after the user switched projects.
      if (this.current()?.id !== p.id) return;
      this.statuses.set(st.statuses);
      this.labels.set(lb.labels);
      this.sprints.set(sp.sprints);
    } finally {
      this.loading.set(false);
    }
  }

  async createProject(key: string, name: string, description = ''): Promise<void> {
    const r = await this.rpc.project.createProject({ key, name, description });
    if (!r.project) return;
    if (!this.ready()) {
      // The list never loaded (Settings is reachable after a failed load), so fetch it
      // rather than showing the new project alone; then switch to the new one.
      try {
        localStorage.setItem(KEY, r.project.id);
      } catch {
        /* ignore; init() then picks the first project */
      }
      await this.init();
      return;
    }
    this.projects.update((l) => [...l, r.project!]);
    await this.select(r.project.id);
  }
}
