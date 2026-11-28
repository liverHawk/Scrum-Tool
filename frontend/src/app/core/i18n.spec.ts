import { TestBed } from '@angular/core/testing';
import { I18n } from './i18n';

describe('I18n', () => {
  let i18n: I18n;
  beforeEach(() => {
    localStorage.clear();
    TestBed.configureTestingModule({});
    i18n = TestBed.inject(I18n);
  });

  it('returns the English source text in English', () => {
    i18n.lang.set('en');
    expect(i18n.t('Create issue')).toBe('Create issue');
    expect(i18n.t('Add to {name}', { name: 'Keep' })).toBe('Add to Keep');
  });

  it('translates to Japanese and substitutes placeholders', () => {
    i18n.lang.set('ja');
    expect(i18n.t('Create issue')).toBe('課題を作成');
    expect(i18n.t('{done}/{total} done', { done: 2, total: 3 })).toBe('2/3 完了');
  });

  it('falls back to the key when there is no translation', () => {
    i18n.lang.set('ja');
    expect(i18n.t('Some brand-new string {n}', { n: 1 })).toBe('Some brand-new string 1');
  });

  it('formats relative times in both languages', () => {
    const twoHoursAgo = new Date(Date.now() - 2 * 3600e3).toISOString();
    i18n.lang.set('en');
    expect(i18n.ago(twoHoursAgo)).toBe('2 hours ago');
    i18n.lang.set('ja');
    expect(i18n.ago(twoHoursAgo)).toBe('2 時間前');
  });

  it('localises short dates', () => {
    i18n.lang.set('ja');
    expect(i18n.shortDate('2026-11-24')).toContain('24');
    expect(i18n.shortDate('2026-11-24')).toContain('11');
    expect(i18n.shortDate('not-a-date')).toBe('not-a-date');
  });
});
