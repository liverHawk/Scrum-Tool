import { Signal, effect, inject, signal } from '@angular/core';
import { ProjectStore } from './project.store';
import { Rpc } from './rpc.service';

/**
 * Ids of issues the semantic index matches for `query` (debounced). Stays empty when the query is
 * blank, search is not configured on the server, or a request fails: it only ever adds matches on top
 * of a screen's plain filter. Call from an injection context (a field initializer or constructor).
 */
export function semanticMatches(query: () => string): Signal<Set<string>> {
  const rpc = inject(Rpc);
  const store = inject(ProjectStore);
  const ids = signal<Set<string>>(new Set());
  let enabled: boolean | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let seq = 0;

  effect((onCleanup) => {
    const q = query().trim();
    const projectId = store.current()?.id;
    const mine = ++seq;
    if (!q || !projectId) {
      ids.set(new Set());
      return;
    }
    timer = setTimeout(async () => {
      try {
        enabled ??= (await rpc.ai.getAiStatus({})).searchEnabled;
        if (!enabled) return;
        const res = await rpc.issue.searchIssues({ projectId, query: q });
        if (mine === seq) ids.set(new Set(res.issues.map((i) => i.id)));
      } catch {
        // A bonus on top of the plain filter; ignore failures.
      }
    }, 400);
    onCleanup(() => clearTimeout(timer));
  });
  return ids;
}
