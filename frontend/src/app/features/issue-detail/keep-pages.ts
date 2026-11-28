/** The fields paging needs from a comment or history row. */
interface Row { createdAt: string; id: string }

/** Orders comments/history rows the way the server pages them: by (createdAt, id). */
function before(a: Row, b: Row): boolean {
  return a.createdAt < b.createdAt || (a.createdAt === b.createdAt && a.id < b.id);
}

/**
 * A reload (after any edit) returns only the latest page of comments and history. Keep the older pages
 * the user already loaded, so an edit doesn't snap the dialog back. Rows newer than the oldest fresh
 * row come from the fresh response, so edits and deletions there are reflected. If more than a page of
 * new rows arrived meanwhile, the fresh page no longer touches what was loaded; keeping the old pages
 * would hide the rows in between, so they are dropped and paging starts over from the fresh token.
 */
export function keepOlderPages<
  T extends { comments: Row[]; history: Row[]; commentsPageToken: string; historyPageToken: string },
>(prev: T | null, fresh: T): T {
  if (!prev) return fresh;
  const out = { ...fresh };
  const oldestComment = fresh.comments[0];
  const newestPrevComment = prev.comments[prev.comments.length - 1];
  if (oldestComment && fresh.commentsPageToken && prev.comments.length > 0 && before(prev.comments[0], oldestComment)
    && !before(newestPrevComment, oldestComment)) { // overlap: no rows between the two
    const older = prev.comments.filter((c) => before(c, oldestComment));
    out.comments = [...older, ...fresh.comments];
    out.commentsPageToken = prev.commentsPageToken;
  }
  const oldestHistory = fresh.history[fresh.history.length - 1];
  const prevOldest = prev.history[prev.history.length - 1];
  const prevNewest = prev.history[0];
  if (oldestHistory && fresh.historyPageToken && prevOldest && before(prevOldest, oldestHistory)
    && !before(prevNewest, oldestHistory)) { // overlap: no rows between the two
    out.history = [...fresh.history, ...prev.history.filter((h) => before(h, oldestHistory))];
    out.historyPageToken = prev.historyPageToken;
  }
  return out;
}
