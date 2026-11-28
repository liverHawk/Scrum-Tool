import { rankAt } from './rank';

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
