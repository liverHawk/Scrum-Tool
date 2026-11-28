import { rankAmong, rankAt } from './rank';

describe('rankAt', () => {
  it('uses 1000 for an empty list', () => expect(rankAt([], 0)).toBe(1000));
  it('goes after the last item', () => expect(rankAt([1000, 2000], 2)).toBe(3000));
  it('goes before the first item without reaching zero', () => {
    const r = rankAt([1000, 2000], 0);
    expect(r).toBe(500);
    expect(r).toBeGreaterThan(0);
  });
  it('goes between neighbours', () => expect(rankAt([1000, 2000, 4000], 2)).toBe(3000));
});

describe('rankAmong', () => {
  const all = [100, 200, 300, 400];
  it('matches rankAt when nothing is hidden', () => {
    for (let i = 0; i <= all.length; i++) expect(rankAmong(all, all, i)).toBe(rankAt(all, i));
  });
  it('lands right after the visible neighbour, before hidden items', () => {
    // 200 and 300 are hidden; drop after the visible 100.
    expect(rankAmong(all, [100, 400], 1)).toBe(150);
  });
  it('lands right before the next visible item when dropped first', () => {
    expect(rankAmong(all, [300, 400], 0)).toBe(250);
  });
  it('appends after the last item when nothing is visible', () => {
    expect(rankAmong(all, [], 0)).toBe(1400);
  });
});
