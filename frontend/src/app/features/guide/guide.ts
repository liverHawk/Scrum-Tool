import { Component, computed, inject } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { MatIconModule } from '@angular/material/icon';
import { RouterLink } from '@angular/router';
import { I18n, Lang, TPipe } from '../../core/i18n';
import { ProjectStore } from '../../core/project.store';

/**
 * A static explainer of Scrum and how each part maps onto this app's screens.
 * The copy is long-form, so it lives here as en/ja pairs instead of in the
 * English-keyed i18n dictionary.
 */
type L = { en: string; ja: string };

/** The same shape with every en/ja pair replaced by the string for one language. */
type Loc<T> = T extends L ? string : T extends readonly (infer U)[] ? Loc<U>[] : T extends object ? { [K in keyof T]: Loc<T[K]> } : T;

function loc<T>(v: T, lang: Lang): Loc<T> {
  if (Array.isArray(v)) return v.map((x) => loc(x, lang)) as Loc<T>;
  if (v && typeof v === 'object') {
    if ('en' in v && 'ja' in v) return (v as L)[lang] as Loc<T>;
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, loc(x, lang)])) as Loc<T>;
  }
  return v as Loc<T>;
}

interface Step { icon: string; title: L; body: L; link?: { path: string; label: L } }
interface Card { icon: string; title: L; body: L; points?: L[]; timebox?: L; link?: { path: string; label: L } }

const TEXT = {
  intro: {
    en: 'Scrum is a lightweight framework for delivering value in short, fixed-length iterations called sprints. A small team plans a slice of work, builds it, shows the result, and improves how it works — then repeats.',
    ja: 'スクラムは、スプリントと呼ばれる短く固定長の反復で価値を届けるための軽量なフレームワークです。小さなチームが作業の一部を計画し、作り、成果を見せ、進め方を改善する。これを繰り返します。',
  },
  pillarsTitle: { en: 'Three pillars of empiricism', ja: '経験主義の3本柱' },
  cycleTitle: { en: 'The sprint cycle', ja: 'スプリントのサイクル' },
  cycleSub: {
    en: 'Each step links to the screen in this app where it happens.',
    ja: '各ステップから、このアプリでそれを行う画面に移動できます。',
  },
  rolesTitle: { en: 'Accountabilities', ja: '3つの責任' },
  eventsTitle: { en: 'Events', ja: 'イベント' },
  artifactsTitle: { en: 'Artifacts and their commitments', ja: '作成物とその確約' },
  glossaryTitle: { en: 'Terms used in this app', ja: 'このアプリで使う用語' },
  valuesTitle: { en: 'Scrum values', ja: 'スクラムの価値基準' },
  timebox: { en: 'Timebox', ja: 'タイムボックス' },
  repeat: { en: 'Repeat with the next sprint', ja: '次のスプリントへ繰り返す' },
  source: {
    en: 'Based on The Scrum Guide (2020) by Ken Schwaber and Jeff Sutherland.',
    ja: 'Ken Schwaber と Jeff Sutherland による『スクラムガイド』(2020年版) に基づいています。',
  },
} satisfies Record<string, L>;

const PILLARS: Card[] = [
  { icon: 'visibility', title: { en: 'Transparency', ja: '透明性' },
    body: { en: 'The work and the process are visible to everyone doing and receiving it.', ja: '作業とプロセスが、関わるすべての人に見える状態にする。' } },
  { icon: 'search', title: { en: 'Inspection', ja: '検査' },
    body: { en: 'Progress toward the goals is checked often to spot problems early.', ja: 'ゴールへの進捗を頻繁に確認し、問題を早く見つける。' } },
  { icon: 'tune', title: { en: 'Adaptation', ja: '適応' },
    body: { en: 'When something drifts off course, the team adjusts as soon as possible.', ja: 'ずれが見つかったら、できるだけ早く進め方を調整する。' } },
];

const CYCLE: Step[] = [
  { icon: 'list_alt', title: { en: 'Product backlog', ja: 'プロダクトバックログ' },
    body: { en: 'An ordered list of everything the product might need. Top items are refined and estimated.', ja: 'プロダクトに必要なものを並べた順序付きリスト。上位の項目ほど詳細化・見積もり済み。' },
    link: { path: '/backlog', label: { en: 'Open Backlog', ja: 'バックログを開く' } } },
  { icon: 'event_note', title: { en: 'Sprint planning', ja: 'スプリントプランニング' },
    body: { en: 'The team agrees on a Sprint Goal and pulls the items it can finish into the sprint.', ja: 'スプリントゴールを決め、完了できる項目をスプリントに取り込む。' },
    link: { path: '/backlog', label: { en: 'Plan in Backlog', ja: 'バックログで計画' } } },
  { icon: 'view_kanban', title: { en: 'Sprint & Daily Scrum', ja: 'スプリントとデイリースクラム' },
    body: { en: 'The team builds the increment and syncs for 15 minutes every day on progress toward the goal.', ja: 'インクリメントを作りながら、毎日15分でゴールへの進捗を確認し合う。' },
    link: { path: '/board', label: { en: 'Open Board', ja: 'ボードを開く' } } },
  { icon: 'insights', title: { en: 'Sprint review', ja: 'スプリントレビュー' },
    body: { en: 'The team shows what it built to stakeholders and updates the backlog with what it learned.', ja: '作ったものを関係者に見せ、学びをもとにバックログを見直す。' },
    link: { path: '/reports', label: { en: 'Open Reports', ja: 'レポートを開く' } } },
  { icon: 'forum', title: { en: 'Retrospective', ja: 'ふりかえり' },
    body: { en: 'The team looks at how it worked and picks concrete improvements for the next sprint.', ja: '進め方を振り返り、次のスプリントで試す具体的な改善を選ぶ。' },
    link: { path: '/retro', label: { en: 'Open Retrospective', ja: 'ふりかえりを開く' } } },
];

const ROLES: Card[] = [
  { icon: 'flag', title: { en: 'Product Owner', ja: 'プロダクトオーナー' },
    body: { en: 'Maximizes the value of the product. Owns the Product Backlog and its order.', ja: 'プロダクトの価値を最大化する。プロダクトバックログとその並び順に責任を持つ。' },
    points: [
      { en: 'States the Product Goal', ja: 'プロダクトゴールを示す' },
      { en: 'Writes and orders backlog items', ja: 'バックログ項目を作成し、並べ替える' },
      { en: 'Makes the backlog transparent and understood', ja: 'バックログを透明にし、理解されるようにする' },
    ] },
  { icon: 'support', title: { en: 'Scrum Master', ja: 'スクラムマスター' },
    body: { en: 'Makes Scrum work for the team and the organization. A true leader who serves the Scrum Team and the larger organization.', ja: 'チームと組織でスクラムが機能するようにする。スクラムチームと組織に奉仕する、真のリーダー。' },
    points: [
      { en: 'Coaches self-management', ja: '自己管理をコーチする' },
      { en: 'Removes impediments', ja: '障害を取り除く' },
      { en: 'Keeps events productive and on time', ja: 'イベントを有意義に、時間内に行えるようにする' },
    ] },
  { icon: 'groups', title: { en: 'Developers', ja: '開発者' },
    body: { en: 'Everyone who builds the increment: engineers, designers, testers and so on.', ja: 'インクリメントを作るすべての人。エンジニア、デザイナー、テスターなど。' },
    points: [
      { en: 'Create the Sprint Backlog', ja: 'スプリントバックログを作る' },
      { en: 'Hold themselves to the Definition of Done', ja: '完成の定義を守る' },
      { en: 'Adapt the plan each day toward the Sprint Goal', ja: '毎日スプリントゴールに向けて計画を調整する' },
    ] },
];

const EVENTS: Card[] = [
  { icon: 'loop', title: { en: 'Sprint', ja: 'スプリント' },
    body: { en: 'The container for all other events. A fixed length of one month or less; a new sprint starts right after the previous one ends.', ja: '他のすべてのイベントを含む入れ物。1か月以内の固定の長さで、前のスプリントが終わるとすぐ次が始まる。' },
    timebox: { en: '≤ 1 month (often 1–2 weeks)', ja: '1か月以内 (1〜2週間が多い)' },
    link: { path: '/backlog', label: { en: 'Start a sprint in Backlog', ja: 'バックログでスプリントを開始' } } },
  { icon: 'event_note', title: { en: 'Sprint Planning', ja: 'スプリントプランニング' },
    body: { en: 'Answers why this sprint is valuable (the Sprint Goal), what can be done, and how it will get done.', ja: 'このスプリントの価値 (スプリントゴール)、何ができるか、どうやって実現するかを決める。' },
    timebox: { en: '≤ 8 hours for a 1-month sprint', ja: '1か月スプリントで最大8時間' } },
  { icon: 'today', title: { en: 'Daily Scrum', ja: 'デイリースクラム' },
    body: { en: 'The Developers inspect progress toward the Sprint Goal and adapt the plan for the next day.', ja: '開発者がスプリントゴールへの進捗を検査し、翌日までの計画を調整する。' },
    timebox: { en: '15 minutes', ja: '15分' },
    link: { path: '/board', label: { en: 'Walk the Board', ja: 'ボードを見ながら' } } },
  { icon: 'slideshow', title: { en: 'Sprint Review', ja: 'スプリントレビュー' },
    body: { en: 'The team and stakeholders inspect the increment and decide what to do next. A working session, not a demo-only meeting.', ja: 'チームと関係者でインクリメントを検査し、次に何をするかを決める。発表会ではなく作業の場。' },
    timebox: { en: '≤ 4 hours for a 1-month sprint', ja: '1か月スプリントで最大4時間' },
    link: { path: '/reports', label: { en: 'Check burndown & velocity', ja: 'バーンダウンとベロシティを確認' } } },
  { icon: 'forum', title: { en: 'Sprint Retrospective', ja: 'スプリントのふりかえり (レトロスペクティブ)' },
    body: { en: 'The team inspects individuals, interactions, processes and tools, and picks the most helpful improvements.', ja: '人、関係性、プロセス、ツールを検査し、最も効果的な改善を選ぶ。' },
    timebox: { en: '≤ 3 hours for a 1-month sprint', ja: '1か月スプリントで最大3時間' },
    link: { path: '/retro', label: { en: 'Run a Keep / Problem / Try', ja: 'KPT でふりかえる' } } },
];

const ARTIFACTS: Card[] = [
  { icon: 'list_alt', title: { en: 'Product Backlog → Product Goal', ja: 'プロダクトバックログ → プロダクトゴール' },
    body: { en: 'The single source of work for the team. The Product Goal is the long-term objective the backlog works toward.', ja: 'チームの作業の唯一の情報源。プロダクトゴールは、バックログが目指す長期的な目標。' },
    link: { path: '/roadmap', label: { en: 'See epics on the Roadmap', ja: 'ロードマップでエピックを見る' } } },
  { icon: 'checklist', title: { en: 'Sprint Backlog → Sprint Goal', ja: 'スプリントバックログ → スプリントゴール' },
    body: { en: 'The Sprint Goal, the items selected for the sprint, and the plan to deliver them. Owned by the Developers.', ja: 'スプリントゴール、選ばれた項目、それを届ける計画。開発者のもの。' },
    link: { path: '/board', label: { en: 'Open Board', ja: 'ボードを開く' } } },
  { icon: 'verified', title: { en: 'Increment → Definition of Done', ja: 'インクリメント → 完成の定義' },
    body: { en: 'A usable step toward the Product Goal. Work counts only once it meets the Definition of Done.', ja: 'プロダクトゴールに向けた、使える状態の成果。完成の定義を満たして初めてインクリメントになる。' } },
];

const GLOSSARY: { term: L; desc: L }[] = [
  { term: { en: 'Epic', ja: 'エピック' }, desc: { en: 'A large body of work split into stories. Shown as bars on the Roadmap.', ja: 'ストーリーに分割される大きな作業のまとまり。ロードマップにバーとして表示される。' } },
  { term: { en: 'Story / Task / Bug', ja: 'ストーリー / タスク / バグ' }, desc: { en: 'Backlog items: user-facing value, technical work, or a defect.', ja: 'バックログ項目。利用者への価値、技術的な作業、不具合。' } },
  { term: { en: 'Subtask', ja: 'サブタスク' }, desc: { en: 'A step inside a story, task or bug. The tree is only one level deep.', ja: 'ストーリー・タスク・バグの中の作業。階層は1段のみ。' } },
  { term: { en: 'Story points', ja: 'ストーリーポイント' }, desc: { en: 'A relative estimate of effort and complexity, not hours.', ja: '作業量と複雑さの相対的な見積もり。時間ではない。' } },
  { term: { en: 'Velocity', ja: 'ベロシティ' }, desc: { en: 'Points completed per sprint. A planning aid, not a performance target.', ja: 'スプリントごとに完了したポイント。計画の目安であり、評価指標ではない。' } },
  { term: { en: 'Burndown', ja: 'バーンダウン' }, desc: { en: 'Remaining points per day against an ideal line, shown in Reports.', ja: '日ごとの残りポイントを理想線と比べたもの。レポートで確認できる。' } },
  { term: { en: 'Rank', ja: 'ランク' }, desc: { en: 'Backlog order. Drag items to change priority.', ja: 'バックログの並び順。ドラッグで優先度を変える。' } },
];

const VALUES: Card[] = [
  { icon: 'handshake', title: { en: 'Commitment', ja: '確約' }, body: { en: 'Commit to the goals and to supporting each other.', ja: 'ゴールの達成と互いの支援に責任を持つ。' } },
  { icon: 'center_focus_strong', title: { en: 'Focus', ja: '集中' }, body: { en: 'Focus on the sprint work to make the best progress.', ja: 'スプリントの作業に集中し、最大の前進を目指す。' } },
  { icon: 'lock_open', title: { en: 'Openness', ja: '公開' }, body: { en: 'Be open about the work and the challenges.', ja: '作業と課題をオープンにする。' } },
  { icon: 'favorite', title: { en: 'Respect', ja: '尊敬' }, body: { en: 'Respect each other as capable, independent people.', ja: '互いを有能で自立した人として尊重する。' } },
  { icon: 'bolt', title: { en: 'Courage', ja: '勇気' }, body: { en: 'Have the courage to do the right thing and tackle hard problems.', ja: '正しいことをし、難しい問題に取り組む勇気を持つ。' } },
];

const CONTENT = { t: TEXT, cycle: CYCLE, pillars: PILLARS, roles: ROLES, events: EVENTS, artifacts: ARTIFACTS, glossary: GLOSSARY, values: VALUES };

@Component({
  selector: 'app-guide',
  imports: [MatIconModule, RouterLink, NgTemplateOutlet, TPipe],
  styles: `
    .page { max-width: 1080px; }
    .page-head p { max-width: 720px; }
    section { margin-bottom: 32px; }
    section > h2 { margin: 0 0 4px; font: 600 18px/24px Roboto, sans-serif; }
    section > .muted { margin: 0 0 12px; font: 400 13px/20px Roboto, sans-serif; }
    section > h2 + .grid { margin-top: 12px; }
    .grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fill, minmax(min(240px, 100%), 1fr)); }
    .grid.wide { grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), 1fr)); }
    .card { display: flex; flex-direction: column; gap: 8px; min-width: 0; padding: 16px; font: 400 14px/20px Roboto, sans-serif; overflow-wrap: anywhere; }
    .card h3 { display: flex; align-items: center; gap: 8px; margin: 0; font: 600 15px/20px Roboto, sans-serif; }
    .card h3 mat-icon { color: var(--mat-sys-primary); font-size: 20px; width: 20px; height: 20px; flex: none; }
    .card p { margin: 0; }
    .card ul { margin: 0; padding-left: 20px; color: var(--mat-sys-on-surface-variant); }
    .card .grow { flex: 1; }
    .tb { display: inline-flex; align-items: center; gap: 4px; align-self: flex-start; }
    .tb mat-icon { font-size: 14px; width: 14px; height: 14px; }
    .go { display: inline-flex; align-items: center; gap: 4px; align-self: flex-start; color: var(--mat-sys-primary); text-decoration: none; font: 500 13px/20px Roboto, sans-serif; }
    .go:hover { text-decoration: underline; }
    .go mat-icon { font-size: 16px; width: 16px; height: 16px; }

    /* Sized by the content area, not the viewport, so the side nav can't squeeze it. */
    .cycle { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(190px, 100%), 1fr)); gap: 12px; list-style: none; margin: 0; padding: 0; }
    .cycle .num { display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; flex: none;
      background: var(--mat-sys-primary); color: var(--mat-sys-on-primary); font: 600 12px/16px Roboto, sans-serif; }
    .loop { display: flex; align-items: center; gap: 6px; margin-top: 10px; font: 500 13px/20px Roboto, sans-serif; color: var(--mat-sys-on-surface-variant); }
    .loop mat-icon { font-size: 18px; width: 18px; height: 18px; }

    dl { display: grid; grid-template-columns: max-content 1fr; gap: 0; margin: 0; padding: 0; overflow: hidden; }
    dt, dd { margin: 0; padding: 10px 16px; font: 400 14px/20px Roboto, sans-serif; border-top: 1px solid var(--mat-sys-outline-variant); }
    dt { font-weight: 600; }
    dt:first-of-type, dt:first-of-type + dd { border-top: 0; }
    @media (max-width: 600px) { dl { grid-template-columns: 1fr; } dd { border-top: 0; padding-top: 0; } }
    .source { margin: 0; font: 400 12px/16px Roboto, sans-serif; }
  `,
  template: `
    @let c = content();
    <ng-template #card let-x>
      <div class="box card">
        <h3><mat-icon aria-hidden="true">{{ x.icon }}</mat-icon>{{ x.title }}</h3>
        <p class="grow">{{ x.body }}</p>
        @if (x.points) { <ul>@for (p of x.points; track $index) { <li>{{ p }}</li> }</ul> }
        @if (x.timebox) { <span class="chip tb"><mat-icon aria-hidden="true">schedule</mat-icon>{{ c.t.timebox }}: {{ x.timebox }}</span> }
        @if (x.link && store.current()) { <a class="go" [routerLink]="x.link.path">{{ x.link.label }}<mat-icon aria-hidden="true">arrow_forward</mat-icon></a> }
      </div>
    </ng-template>

    <div class="page">
      <div class="page-head">
        <h1>{{ 'Scrum guide' | t }}</h1>
        <p class="muted">{{ c.t.intro }}</p>
      </div>

      <section>
        <h2>{{ c.t.cycleTitle }}</h2>
        <p class="muted">{{ c.t.cycleSub }}</p>
        <ol class="cycle" role="list">
          @for (s of c.cycle; track $index) {
            <li class="box card">
              <h3><span class="num">{{ $index + 1 }}</span>{{ s.title }}</h3>
              <p class="grow">{{ s.body }}</p>
              @if (s.link && store.current()) { <a class="go" [routerLink]="s.link.path">{{ s.link.label }}<mat-icon aria-hidden="true">arrow_forward</mat-icon></a> }
            </li>
          }
        </ol>
        <div class="loop"><mat-icon aria-hidden="true">replay</mat-icon>{{ c.t.repeat }}</div>
      </section>

      <section>
        <h2>{{ c.t.pillarsTitle }}</h2>
        <div class="grid">@for (x of c.pillars; track $index) { <ng-container *ngTemplateOutlet="card; context: { $implicit: x }" /> }</div>
      </section>

      <section>
        <h2>{{ c.t.rolesTitle }}</h2>
        <div class="grid wide">@for (x of c.roles; track $index) { <ng-container *ngTemplateOutlet="card; context: { $implicit: x }" /> }</div>
      </section>

      <section>
        <h2>{{ c.t.eventsTitle }}</h2>
        <div class="grid wide">@for (x of c.events; track $index) { <ng-container *ngTemplateOutlet="card; context: { $implicit: x }" /> }</div>
      </section>

      <section>
        <h2>{{ c.t.artifactsTitle }}</h2>
        <div class="grid wide">@for (x of c.artifacts; track $index) { <ng-container *ngTemplateOutlet="card; context: { $implicit: x }" /> }</div>
      </section>

      <section>
        <h2>{{ c.t.glossaryTitle }}</h2>
        <dl class="box">
          @for (g of c.glossary; track $index) { <dt>{{ g.term }}</dt><dd>{{ g.desc }}</dd> }
        </dl>
      </section>

      <section>
        <h2>{{ c.t.valuesTitle }}</h2>
        <div class="grid">@for (x of c.values; track $index) { <ng-container *ngTemplateOutlet="card; context: { $implicit: x }" /> }</div>
      </section>

      <p class="muted source">{{ c.t.source }}</p>
    </div>
  `,
})
export class Guide {
  private readonly i18n = inject(I18n);
  /** Links go to project screens, so they are hidden until a project exists. */
  protected readonly store = inject(ProjectStore);
  /** Resolved once per language change rather than per string on every change-detection pass. */
  protected readonly content = computed(() => loc(CONTENT, this.i18n.lang()));
}
