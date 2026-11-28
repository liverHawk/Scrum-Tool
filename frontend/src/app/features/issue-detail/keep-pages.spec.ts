import { describe, expect, it } from 'vitest';
import { keepOlderPages } from './keep-pages';

const row = (id: string, createdAt: string) => ({ id, createdAt });
const t = (s: number) => `2026-01-01T00:00:${String(s).padStart(2, '0')}.000000000Z`;

describe('keepOlderPages', () => {
  it('returns the fresh response when nothing older was loaded', () => {
    const fresh = { comments: [row('c2', t(2))], history: [row('h2', t(2))], commentsPageToken: 'x', historyPageToken: 'y' };
    expect(keepOlderPages(null, fresh)).toBe(fresh);
    const prev = { ...fresh };
    expect(keepOlderPages(prev, fresh)).toEqual(fresh);
  });

  it('keeps older loaded pages and their tokens after a reload', () => {
    const prev = {
      comments: [row('c0', t(0)), row('c1', t(1)), row('c2', t(2))], commentsPageToken: 'older-c',
      history: [row('h2', t(2)), row('h1', t(1)), row('h0', t(0))], historyPageToken: 'older-h',
    };
    // A new comment arrived: the fresh latest page now starts at c2.
    const fresh = {
      comments: [row('c2', t(2)), row('c3', t(3))], commentsPageToken: 'page-c',
      history: [row('h3', t(3)), row('h2', t(2))], historyPageToken: 'page-h',
    };
    const out = keepOlderPages(prev, fresh);
    expect(out.comments.map((c) => c.id)).toEqual(['c0', 'c1', 'c2', 'c3']);
    expect(out.commentsPageToken).toBe('older-c');
    expect(out.history.map((h) => h.id)).toEqual(['h3', 'h2', 'h1', 'h0']);
    expect(out.historyPageToken).toBe('older-h');
  });

  it('takes the fresh page alone when it has no older rows', () => {
    const prev = { comments: [row('c0', t(0)), row('c1', t(1))], commentsPageToken: 'older', history: [], historyPageToken: '' };
    const fresh = { comments: [row('c0', t(0)), row('c1', t(1))], commentsPageToken: '', history: [], historyPageToken: '' };
    expect(keepOlderPages(prev, fresh)).toEqual(fresh);
  });

  it('breaks same-timestamp ties by id, like the server', () => {
    const prev = { comments: [row('a', t(5)), row('b', t(5))], commentsPageToken: 'older', history: [], historyPageToken: '' };
    const fresh = { comments: [row('b', t(5))], commentsPageToken: 'tok', history: [], historyPageToken: '' };
    expect(keepOlderPages(prev, fresh).comments.map((c) => c.id)).toEqual(['a', 'b']);
  });

  it('drops loaded older pages when new rows left a gap before the fresh page', () => {
    const prev = {
      comments: [row('c0', t(0)), row('c1', t(1))], commentsPageToken: 'older-c',
      history: [row('h1', t(1)), row('h0', t(0))], historyPageToken: 'older-h',
    };
    // c2..c4 arrived; the fresh page (c5, c6) doesn't reach back to c1, so c2..c4 sit in between.
    const fresh = {
      comments: [row('c5', t(5)), row('c6', t(6))], commentsPageToken: 'page-c',
      history: [row('h6', t(6)), row('h5', t(5))], historyPageToken: 'page-h',
    };
    expect(keepOlderPages(prev, fresh)).toEqual(fresh);
  });
});
