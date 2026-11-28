import { Component, ElementRef, OnDestroy, computed, effect, inject, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { Chart, Plugin, registerables } from 'chart.js';
import { SprintStatus } from '../../../gen/jira/v1/common_pb';
import { ProjectStore } from '../../core/project.store';
import { Rpc, errorMessage } from '../../core/rpc.service';
import { I18n, TPipe } from '../../core/i18n';

Chart.register(...registerables);

/** Resolves a (possibly light-dark()) theme token to a concrete color the canvas can use. */
const css = (name: string, fallback: string) => {
  const probe = document.createElement('span');
  probe.style.color = `var(${name}, ${fallback})`;
  document.body.appendChild(probe);
  const resolved = getComputedStyle(probe).color;
  probe.remove();
  return resolved || fallback;
};

const iso = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

interface Burndown { dates: string[]; ideal: number[]; actual: (number | null)[] }

@Component({
  selector: 'app-reports',
  imports: [FormsModule, MatIconModule, TPipe],
  styles: `
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(380px, 1fr)); gap: 20px; }
    @media (max-width: 480px) { .grid { grid-template-columns: 1fr; } }
    .head { display: flex; align-items: flex-start; gap: 12px; }
    .head > div { flex: 1; }
    .head .sel { width: 185px; }
    .head .sel select { height: 32px; padding: 0 28px 0 10px; font-size: 12px; letter-spacing: .2px; background: var(--mat-sys-surface-container-low); }
    .head .sel mat-icon { top: 7px; font-size: 16px; width: 16px; height: 16px; }
    .avg { padding: 4px 12px; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .legend { display: flex; gap: 16px; margin: 16px 0 8px; font: 500 12px/16px Roboto, sans-serif; letter-spacing: .2px; }
    .legend span { display: inline-flex; align-items: center; gap: 8px; }
    .swatch { width: 12px; height: 12px; border-radius: 3px; }
    .line-s { width: 20px; height: 0; border-top: 2px solid; }
    .line-s.dash { border-top-style: dashed; }
    .canvas { position: relative; height: 250px; }
  `,
  template: `
    <div class="page">
      <div class="page-head">
        <h1>{{ 'Reports' | t }}</h1>
        <p class="muted">{{ 'Monitor sprint burndown pacing and historical team velocity.' | t }}</p>
      </div>
      @if (error()) { <p class="error-text" role="alert">{{ error() }}</p> }
      <div class="grid">
        <section class="panel-card" [attr.aria-label]="'Burndown' | t">
          <div class="head">
            <div><h2>{{ 'Burndown' | t }}</h2><p class="sub">{{ 'Story points remaining' | t }}</p></div>
            @if (reportable().length) {
              <label class="sel"><select [attr.aria-label]="'Sprint' | t" [ngModel]="sprintId()" (ngModelChange)="sprintId.set($event)">
                @for (s of reportable(); track s.id) { <option [ngValue]="s.id">{{ s.name }}{{ s.status === active ? ' (' + ('Active' | t) + ')' : '' }}</option> }
              </select><mat-icon>expand_more</mat-icon></label>
            }
          </div>
          @if (!reportable().length) { <p class="muted">{{ 'Start a sprint to see its burndown.' | t }}</p> }
          @else if (!hasPoints()) { <p class="muted">{{ 'This sprint has no dates yet.' | t }}</p> }
          @else {
            <div class="legend">
              <span><i class="line-s dash" style="border-color: var(--mat-sys-outline)"></i>{{ 'Ideal' | t }}</span>
              <span><i class="line-s" style="border-color: var(--mat-sys-primary)"></i>{{ 'Remaining' | t }}</span>
            </div>
          }
          <div class="canvas" [hidden]="!hasPoints()"><canvas #burn role="img" [attr.aria-label]="'Burndown chart' | t"></canvas></div>
        </section>
        <section class="panel-card" [attr.aria-label]="'Velocity' | t">
          <div class="head">
            <div><h2>{{ 'Velocity' | t }}</h2><p class="sub">{{ 'Story points per sprint' | t }}</p></div>
            @if (velocityBars()) { <span class="chip avg">{{ 'Avg: {n} pts' | t: { n: average() } }}</span> }
          </div>
          @if (!velocityBars()) { <p class="muted">{{ 'No finished or active sprints yet.' | t }}</p> }
          @else {
            <div class="legend">
              <span><i class="swatch" style="background: var(--mat-sys-secondary-container)"></i>{{ 'Committed' | t }}</span>
              <span><i class="swatch" style="background: var(--mat-sys-primary)"></i>{{ 'Completed' | t }}</span>
            </div>
          }
          <div class="canvas" [hidden]="!velocityBars()"><canvas #vel role="img" [attr.aria-label]="'Velocity chart' | t"></canvas></div>
        </section>
      </div>
    </div>
  `,
})
export class Reports implements OnDestroy {
  private readonly store = inject(ProjectStore);
  private readonly rpc = inject(Rpc);
  private readonly i18n = inject(I18n);
  private readonly burnEl = viewChild<ElementRef<HTMLCanvasElement>>('burn');
  private readonly velEl = viewChild<ElementRef<HTMLCanvasElement>>('vel');
  private charts: Chart[] = [];

  protected readonly active = SprintStatus.ACTIVE;
  protected readonly error = signal('');
  protected readonly sprintId = signal('');
  protected readonly reportable = computed(() => this.store.sprints().filter((s) => s.status !== SprintStatus.FUTURE));
  protected readonly burndown = signal<Burndown | null>(null);
  protected readonly velocity = signal<{ labels: string[]; committed: number[]; completed: number[] } | null>(null);
  protected readonly hasPoints = computed(() => (this.burndown()?.dates.length ?? 0) > 0);
  protected readonly velocityBars = computed(() => (this.velocity()?.labels.length ?? 0) > 0);
  protected readonly average = computed(() => {
    const done = this.velocity()?.completed ?? [];
    return done.length ? Math.round(done.reduce((a, b) => a + b, 0) / done.length) : 0;
  });

  constructor() {
    // Default selection: the active sprint, else the most recent one.
    effect(() => {
      const list = this.reportable();
      if (list.length && !list.some((s) => s.id === this.sprintId())) {
        this.sprintId.set((list.find((s) => s.status === SprintStatus.ACTIVE) ?? list[list.length - 1]).id);
      }
    });
    effect(() => {
      const id = this.sprintId();
      if (id) void this.loadBurndown(id);
    });
    effect(() => {
      const p = this.store.current();
      if (p) void this.loadVelocity(p.id);
    });
    // Redraw on language change too: chart text is rendered on a canvas, outside Angular's templates.
    effect(() => { this.i18n.lang(); this.draw('burn', this.burnEl()?.nativeElement, this.burndown()); });
    effect(() => { this.i18n.lang(); this.draw('vel', this.velEl()?.nativeElement, this.velocity()); });
  }

  ngOnDestroy(): void {
    this.charts.forEach((c) => c.destroy());
  }

  private async loadBurndown(sprintId: string): Promise<void> {
    try {
      const r = await this.rpc.report.getBurndownReport({ sprintId });
      if (this.sprintId() !== sprintId) return; // a newer selection won
      this.burndown.set({
        dates: r.points.map((p) => p.date),
        ideal: r.points.map((p) => p.idealRemaining),
        actual: r.points.map((p) => (p.actualRemaining < 0 ? null : p.actualRemaining)), // < 0 = future day
      });
      this.error.set('');
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  private async loadVelocity(projectId: string): Promise<void> {
    try {
      const r = await this.rpc.report.getVelocityReport({ projectId });
      this.velocity.set({
        labels: r.bars.map((b) => b.sprintName),
        committed: r.bars.map((b) => b.committedPoints),
        completed: r.bars.map((b) => b.completedPoints),
      });
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  private draw(key: 'burn' | 'vel', canvas: HTMLCanvasElement | undefined, data: unknown): void {
    if (!canvas || !data) return;
    Chart.getChart(canvas)?.destroy();
    const primary = css('--mat-sys-primary', '#0b57d0');
    const outline = css('--mat-sys-outline', '#737785');
    const grid = css('--mat-sys-outline-variant', '#c3c6d6');
    const light = css('--mat-sys-secondary-container', '#b6c8fe');
    const text = css('--mat-sys-on-surface', '#191b23');
    const font = { family: 'Roboto, sans-serif', size: 11 };
    const scales = {
      x: { grid: { display: false }, border: { display: false }, ticks: { color: text, font } },
      y: { beginAtZero: true, border: { display: false }, grid: { color: grid }, ticks: { color: text, font, padding: 8, maxTicksLimit: 6, precision: 0 } },
    };
    const base = { responsive: true, maintainAspectRatio: false, color: text, plugins: { legend: { display: false } } };

    if (key === 'burn') {
      const d = data as Burndown;
      const today = iso(new Date());
      const todayIdx = d.dates.indexOf(today);
      const step = Math.max(1, Math.ceil(d.dates.length / 4));
      const labels = d.dates.map((x) => (x === today ? this.i18n.t('Today') : this.i18n.shortDate(x)));
      // Dotted vertical marker at today, like the design.
      const marker: Plugin<'line'> = {
        id: 'today',
        afterDatasetsDraw: (c) => {
          if (todayIdx < 0) return;
          const x = c.scales['x'].getPixelForValue(todayIdx);
          const { top, bottom } = c.chartArea;
          const g = c.ctx;
          g.save(); g.strokeStyle = grid; g.setLineDash([2, 3]); g.beginPath(); g.moveTo(x, top); g.lineTo(x, bottom); g.stroke(); g.restore();
        },
      };
      this.charts.push(new Chart(canvas, {
        type: 'line',
        plugins: [marker],
        data: { labels, datasets: [
          { label: this.i18n.t('Ideal'), data: d.ideal, borderColor: outline, borderDash: [4, 4], borderWidth: 1.5, pointRadius: 0 },
          { label: this.i18n.t('Remaining'), data: d.actual, borderColor: primary, backgroundColor: primary, borderWidth: 2, spanGaps: false, tension: 0,
            pointRadius: (c) => (c.dataIndex === todayIdx ? 4 : 0) },
        ] },
        options: { ...base, scales: { ...scales, x: { ...scales.x, ticks: { ...scales.x.ticks, autoSkip: false, maxRotation: 0,
          callback: (_v, i) => (i === 0 || i === d.dates.length - 1 || i === todayIdx || (i % step === 0 && Math.abs(i - todayIdx) >= step / 2) ? labels[i] : '') } } } },
      }));
    } else {
      const d = data as NonNullable<ReturnType<typeof this.velocity>>;
      this.charts.push(new Chart(canvas, {
        type: 'bar',
        data: { labels: d.labels, datasets: [
          { label: this.i18n.t('Committed'), data: d.committed, backgroundColor: light, borderRadius: 2 },
          { label: this.i18n.t('Completed'), data: d.completed, backgroundColor: primary, borderRadius: 2 },
        ] },
        options: { ...base, datasets: { bar: { barPercentage: 0.9, categoryPercentage: 0.5 } }, scales },
      }));
    }
  }
}
