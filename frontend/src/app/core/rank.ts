/**
 * Rank for an item dropped at `index` in a list ordered by ascending rank.
 * `ranks` are the ranks of the target list WITHOUT the dragged item. The result is
 * always > 0 because the server ignores non-positive ranks.
 */
export function rankAt(ranks: readonly number[], index: number): number {
  const prev = index > 0 ? ranks[index - 1] : undefined;
  const next = index < ranks.length ? ranks[index] : undefined;
  if (prev !== undefined && next !== undefined) return (prev + next) / 2;
  if (prev !== undefined) return prev + 1000;
  if (next !== undefined) return next / 2;
  return 1000;
}

/**
 * Like `rankAt`, for a list that is only partly visible (filters or search hide some items).
 * `all` are the ranks of every item in the target list and `shown` the visible subset, both ascending and
 * WITHOUT the dragged item. The item lands right next to its visible neighbour, so it never jumps past
 * hidden items once the filter is cleared.
 */
export function rankAmong(all: readonly number[], shown: readonly number[], index: number): number {
  const prev = index > 0 ? shown[index - 1] : undefined;
  const next = index < shown.length ? shown[index] : undefined;
  if (prev !== undefined) {
    const after = all.find((r) => r > prev);
    return after !== undefined ? (prev + after) / 2 : prev + 1000;
  }
  if (next !== undefined) {
    const before = [...all].reverse().find((r) => r < next);
    return before !== undefined ? (before + next) / 2 : next / 2;
  }
  return rankAt(all, all.length);
}
