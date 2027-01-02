<script lang="ts">
  import type { HistoryDay, ServerHistory } from '#lib/types.ts';
  import { durationLabel,percentLabel,reasonLabel,timeLabel } from '#lib/presentation.ts';
  import PeriodChart from './PeriodChart.svelte';
  export let history: ServerHistory | null;
  export let now: number;
  const shortLog = 5;
  let length: 7 | 30 = 7;
  let allOutages = false;
  let activeDay = -1;
  // The day is a Kyiv calendar date, not a moment: format it without a time zone shift.
  const dayLabel = (date: string) => new Date(date+'T00:00:00Z').toLocaleDateString('uk-UA',{timeZone:'UTC',day:'2-digit',month:'2-digit'});
  const dayOf = (value: string) => timeLabel(value,true).split(',')[0];
  const endLabel = (from: string, to: string) => timeLabel(to,dayOf(from) !== dayOf(to));
  const number = (value: number | null) => value === null ? '—' : value.toLocaleString('uk-UA',{maximumFractionDigits:1});
  const level = (day: HistoryDay) => day.percent === null ? 'none' : day.percent === 100 ? 'ok' : day.percent >= 95 ? 'some' : 'bad';
  const levels = [['ok','без збоїв'],['some','простій до 5%'],['bad','простій понад 5%'],['none','немає даних']];
  const uptimeText = (day: HistoryDay) => day.percent === null ? 'немає даних' : percentLabel(day.percent)+(day.downSeconds ? ', простій '+durationLabel(day.downSeconds) : '');
  // A checked bucket without players means the server never answered in it.
  const playerLines = (checked: boolean, peak: number | null, average: number | null) =>
    !checked ? ['Немає перевірок'] : peak === null ? ['Сервер не відповідав'] : ['Пік: '+number(peak),'У середньому: '+number(average)];
  $: period = history && (length === 7 ? history.week : history.month);
  $: days = history ? history.days.slice(-length) : [];
  $: points = !history ? [] : length === 7
    ? history.hours.map(h => ({label:timeLabel(h.start,true),value:h.checked ? h.peak ?? 0 : null,lines:playerLines(h.checked,h.peak,h.average)}))
    : days.map(d => ({label:dayLabel(d.date),value:d.percent !== null ? d.peak ?? 0 : null,lines:playerLines(d.percent !== null,d.peak,d.average)}));
  $: peak = points.reduce<number | null>((n,p) => p.value === null ? n : Math.max(n ?? 0,p.value),null);
  $: ticks = points.length ? [0,Math.floor(points.length/2),points.length-1].map(i => length === 7 ? timeLabel(history!.hours[i].start,true) : points[i].label) : [];
  $: outages = (history?.outages ?? []).filter(o => !o.endedAt || Date.parse(o.endedAt) > now-length*864e5);
  $: shown = allOutages ? outages : outages.slice(0,shortLog);
  function choose(value: 7 | 30) { length = value; allOutages = false; activeDay = -1; }
</script>
<section class="panel history-panel">
  <div class="panel-heading"><h2>Історія та збої</h2><div class="period-switch" role="group" aria-label="Період історії"><button aria-pressed={length===7} on:click={() => choose(7)}>7 днів</button><button aria-pressed={length===30} on:click={() => choose(30)}>30 днів</button></div></div>
  {#if !history || !period}<div class="chart-empty">Не вдалося завантажити історію. Спробуємо ще раз автоматично.</div>
  {:else if history.month.percent === null}<div class="chart-empty">Історія з’явиться після перших перевірок сервера</div>
  {:else}
    <dl class="history-totals">
      <div><dt>Аптайм</dt><dd>{period.percent === null ? '—' : percentLabel(period.percent)}</dd></div>
      <div><dt>Збоїв</dt><dd>{period.outages}</dd></div>
      <div><dt>Простій</dt><dd>{period.outages ? durationLabel(period.downSeconds) : 'не було'}</dd></div>
      <div><dt>Пік гравців</dt><dd>{number(peak)}</dd></div>
    </dl>
    <h3>Онлайн <span>{length === 7 ? 'найбільше гравців за годину' : 'найбільше гравців за день'}</span></h3>
    <PeriodChart {points} {ticks} description={'Онлайн за '+length+' днів, пік '+number(peak)} />
    <h3>Аптайм <span>{activeDay >= 0 && days[activeDay] ? dayLabel(days[activeDay].date)+': '+uptimeText(days[activeDay]) : 'за кожен день'}</span></h3>
    <div class="uptime-days" role="img" aria-label={'Аптайм за кожен із '+length+' днів, подробиці в таблиці нижче'} on:pointerleave={() => activeDay=-1}>
      {#each days as day,i (day.date)}<span role="presentation" class="uptime-day" data-level={level(day)} title={dayLabel(day.date)+': '+uptimeText(day)} on:pointerenter={() => activeDay=i}><i></i></span>{/each}
    </div>
    <div class="chart-times"><span>{dayLabel(days[0].date)}</span><span>сьогодні</span></div>
    <ul class="uptime-legend">{#each levels as [id,label]}<li><span class="uptime-day" data-level={id}><i></i></span>{label}</li>{/each}</ul>
    <details class="history-table"><summary>Показати таблицею</summary><div><table><thead><tr><th scope="col">День</th><th scope="col">Аптайм</th><th scope="col">Простій</th><th scope="col">Пік</th><th scope="col">У середньому</th></tr></thead><tbody>
      {#each [...days].reverse() as day (day.date)}<tr><th scope="row">{dayLabel(day.date)}</th><td>{day.percent === null ? '—' : percentLabel(day.percent)}</td><td>{day.downSeconds ? durationLabel(day.downSeconds) : '—'}</td><td>{number(day.peak)}</td><td>{number(day.average)}</td></tr>{/each}
    </tbody></table></div></details>
    <h3>Журнал збоїв</h3>
    {#if outages.length}
      <ul class="outage-log">{#each shown as outage (outage.startedAt)}
        <li data-open={!outage.endedAt}><div><strong>{reasonLabel(outage.reason)}</strong><span>{timeLabel(outage.startedAt,true)} — {outage.endedAt ? endLabel(outage.startedAt,outage.endedAt) : 'досі'}</span></div><span class="outage-duration">{outage.endedAt ? '' : 'триває '}{durationLabel(((outage.endedAt ? Date.parse(outage.endedAt) : now)-Date.parse(outage.startedAt))/1000)}</span></li>
      {/each}</ul>
      {#if shown.length < outages.length}<button class="button" on:click={() => allOutages=true}>Показати ще {outages.length-shown.length}</button>
      {:else if period.outages > outages.length}<p class="small muted">Показано останні {outages.length} із {period.outages}.</p>{/if}
    {:else}<p class="muted history-none">За цей період збоїв не зафіксовано.</p>{/if}
    <p class="small muted">Час збоїв приблизний: його точність залежить від частоти перевірок. Час і дні — за Києвом.</p>
  {/if}
</section>
<style>
  .history-panel { min-width:0; }
  h3 { margin:28px 0 14px; font-size:13px; font-weight:600; }
  h3 span { margin-left:6px; font-size:12px; font-weight:400; color:hsl(var(--muted-foreground)); }
  .period-switch { display:flex; flex-shrink:0; gap:2px; padding:2px; border:1px solid hsl(var(--border)); border-radius:7px; }
  .period-switch button { min-height:32px; padding:0 12px; border-radius:5px; font-size:12px; color:hsl(var(--muted-foreground)); white-space:nowrap; }
  .period-switch button[aria-pressed='true'] { background:hsl(var(--muted)); color:hsl(var(--foreground)); font-weight:500; }
  .history-totals { display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:16px; margin:22px 0 0; }
  .history-totals dt { font-size:12px; color:hsl(var(--muted-foreground)); }
  .history-totals dd { margin:5px 0 0; font-size:18px; font-weight:600; letter-spacing:-.02em; }
  .uptime-days { display:flex; gap:2px; height:36px; }
  .uptime-day { display:flex; align-items:flex-end; flex:1; min-width:0; height:100%; }
  /* Height repeats what color says, so the days differ without color too. */
  .uptime-day i { width:100%; height:100%; border-radius:3px; background:var(--chart); }
  .uptime-day[data-level='some'] i { height:70%; background:#c98a12; }
  .uptime-day[data-level='bad'] i { height:40%; background:#c9403a; }
  .uptime-day[data-level='none'] i { height:12%; background:hsl(var(--muted-foreground)/.45); }
  .uptime-days .uptime-day:hover i { opacity:.75; }
  .uptime-legend { display:flex; flex-wrap:wrap; gap:6px 18px; margin:14px 0 0; padding:0; list-style:none; font-size:11px; color:hsl(var(--muted-foreground)); }
  .uptime-legend li { display:flex; align-items:center; gap:6px; }
  .uptime-legend .uptime-day { flex:none; width:8px; height:14px; }
  .uptime-legend .uptime-day i { border-radius:2px; }
  .history-table { margin-top:16px; font-size:12px; }
  .history-table summary { cursor:pointer; width:max-content; color:hsl(var(--muted-foreground)); }
  .history-table div { max-height:320px; margin-top:10px; overflow:auto; }
  .history-table table { width:100%; border-collapse:collapse; font-variant-numeric:tabular-nums; }
  .history-table th,.history-table td { padding:7px 8px; border-bottom:1px solid hsl(var(--border)); text-align:right; font-weight:400; white-space:nowrap; }
  .history-table th:first-child { padding-left:0; text-align:left; }
  .history-table thead th { color:hsl(var(--muted-foreground)); }
  .outage-log { margin:0 0 14px; padding:0; list-style:none; }
  .outage-log li { display:flex; align-items:center; justify-content:space-between; gap:16px; padding:12px 0; border-bottom:1px solid hsl(var(--border)); font-size:13px; }
  .outage-log li:first-child { padding-top:0; }
  .outage-log div { display:grid; gap:3px; min-width:0; }
  .outage-log strong { font-weight:500; }
  .outage-log div span { font-size:12px; color:hsl(var(--muted-foreground)); font-variant-numeric:tabular-nums; }
  .outage-duration { flex-shrink:0; font-variant-numeric:tabular-nums; }
  li[data-open='true'] .outage-duration { color:#b54343; font-weight:500; }
  :global(.dark) li[data-open='true'] .outage-duration { color:#f18f8f; }
  .history-none { font-size:13px; }
  .history-none + p,.button + p { margin-top:14px; }
  @media (max-width:760px) { .history-totals { grid-template-columns:repeat(2,minmax(0,1fr)); } .period-switch button { min-height:38px; } }
</style>
