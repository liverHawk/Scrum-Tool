import { Issue } from '../../gen/jira/v1/common_pb';
import { Signal, computed, effect, inject, signal } from '@angular/core';
import { ProjectStore } from './project.store';
import { Rpc } from './rpc.service';

let statusCheck: Promise<boolean> | undefined;

/** Whether the server has semantic search configured; asked once per page load, retried after a failure. */
function searchEnabled(rpc: Rpc): Promise<boolean> {
  if (!statusCheck) {
    const mine = rpc.ai.getAiStatus({}).then((s) => s.searchEnabled);
    statusCheck = mine;
    mine.catch(() => {
      if (statusCheck === mine) statusCheck = undefined;
    });
  }
  return statusCheck;
}

/**
 * Issues the semantic index matches for `query` (debounced). Stays empty when the query is
 * blank, search is not configured on the server, or a request fails: it only ever adds matches on top
 * of a screen's plain filter. Call from an injection context (a field initializer or constructor).
 */
export function semanticMatches(query: () => string): Signal<Issue[]> {
  const rpc = inject(Rpc);
  const store = inject(ProjectStore);
  const found = signal<Issue[]>([]);
  let timer: ReturnType<typeof setTimeout> | undefined;
  let seq = 0;
  let lastQ = '';

  effect((onCleanup) => {
    const q = query().trim();
    const projectId = store.current()?.id;
    const mine = ++seq;
    // Keep the hits while the user extends or trims the same query (no flicker); drop them for a new topic.
    if (!q || !(q.startsWith(lastQ) || lastQ.startsWith(q))) found.set([]);
    lastQ = q;
    // Skip one-character queries: they cost a paid call and the plain filter already handles them.
    if ([...q].length < 2 || !projectId) {
      found.set([]);
      return;
    }
    timer = setTimeout(async () => {
      try {
        if (!(await searchEnabled(rpc))) {
          if (mine === seq) found.set([]);
          return;
        }
        const res = await rpc.issue.searchIssues({ projectId, query: q });
        if (mine === seq) found.set(res.issues);
      } catch {
        // A bonus on top of the plain filter; drop stale matches instead of surfacing the error.
        if (mine === seq) found.set([]);
      }
    }, 500);
    onCleanup(() => clearTimeout(timer));
  });
  return found;
}

/** Case-insensitive title/key substring match; `q` must already be trimmed and lower-cased. */
export function plainMatch(i: Issue, q: string): boolean {
  return i.title.toLowerCase().includes(q) || i.key.toLowerCase().includes(q);
}

/** Ids of semantic hits shown only because the plain filter missed them (these get the "Related" tag). */
export function relatedIdsFor(search: string, hits: Issue[]): Set<string> {
  const q = search.trim().toLowerCase();
  if (!q) return new Set();
  return new Set(hits.filter((m) => !plainMatch(m, q)).map((m) => m.id));
}

/**
 * Search wiring shared by the board and backlog: `shows(i)` is the screen's text filter (plain match, plus
 * semantic hits), and `relatedIds` marks the cards that are only there because of the semantic hits.
 * Call from an injection context. `shows` reads signals, so use it inside `computed`.
 */
export function issueSearch(search: () => string): { relatedIds: Signal<Set<string>>; shows: (i: Issue) => boolean } {
  const hits = semanticMatches(search);
  const relatedIds = computed(() => relatedIdsFor(search(), hits()));
  return {
    relatedIds,
    shows: (i) => {
      const q = search().trim().toLowerCase();
      return !q || plainMatch(i, q) || relatedIds().has(i.id);
    },
  };
}
