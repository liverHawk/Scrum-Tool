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
