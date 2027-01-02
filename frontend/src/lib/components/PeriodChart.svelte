<script lang="ts">
  import { axisMax } from '#lib/presentation.ts';
  // value: null where nothing was checked, so the line breaks instead of dropping to zero.
  export let points: { label: string; value: number | null; lines: string[] }[];
  export let ticks: string[];
  export let description: string;
  let active = -1;
  $: if (active >= points.length) active = -1;
  $: max = axisMax(points.reduce((n,p) => Math.max(n,p.value ?? 0),0));
  const x = (i: number, total: number) => (i+.5)/total*100;
  const y = (value: number, top: number) => 100-value/top*100;
  $: segments = points.reduce<string[][]>((all,p,i) => {
    if (p.value === null) return all;
    const point = x(i,points.length).toFixed(3)+','+y(p.value,max).toFixed(2);
    if (i && points[i-1].value !== null) all[all.length-1].push(point); else all.push([point]);
    return all;
  },[]);
  function move(event: PointerEvent) {
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    active = Math.min(points.length-1,Math.max(0,Math.floor((event.clientX-box.left)/box.width*points.length)));
  }
  const firstX = (segment: string[]) => segment[0].split(',')[0];
  const lastX = (segment: string[]) => segment[segment.length-1].split(',')[0];
</script>
<figure class="period-chart">
  <div class="period-axis" aria-hidden="true"><span>{max.toLocaleString('uk-UA')}</span><span>{(max/2).toLocaleString('uk-UA')}</span><span>0</span></div>
  <div class="period-plot" role="img" aria-label={description} on:pointermove={move} on:pointerdown={move} on:pointerleave={() => active=-1}>
    <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
      {#each [0,50,100] as line}<line x1="0" x2="100" y1={line} y2={line} class="chart-grid" vector-effect="non-scaling-stroke" />{/each}
      {#each segments as segment}
        <polygon points={firstX(segment)+',100 '+segment.join(' ')+' '+lastX(segment)+',100'} class="chart-area" />
        <!-- A lone point has no length; the round cap draws it as a dot. -->
        <polyline points={segment.join(' ')+(segment.length===1?' '+segment[0]:'')} fill="none" class="chart-line" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
      {/each}
    </svg>
    {#if active >= 0}
      {@const point = points[active]}
      {@const left = x(active,points.length)}
      <span class="period-cursor" style={'left:'+left+'%'}></span>
      {#if point.value !== null}<span class="period-dot" style={'left:'+left+'%;top:'+y(point.value,max)+'%'}></span>{/if}
      <div class="period-tooltip" class:flip={left>50} style={'left:'+left+'%'}><strong>{point.label}</strong>{#each point.lines as line}<span>{line}</span>{/each}</div>
    {/if}
  </div>
  <figcaption class="chart-times">{#each ticks as tick}<span>{tick}</span>{/each}</figcaption>
</figure>
<style>
  .period-chart { display:grid; grid-template-columns:auto minmax(0,1fr); column-gap:10px; }
  .period-axis { display:flex; flex-direction:column; justify-content:space-between; margin:-7px 0; text-align:right; font-size:11px; line-height:14px; color:hsl(var(--muted-foreground)); font-variant-numeric:tabular-nums; }
  .period-plot { position:relative; height:170px; touch-action:pan-y; }
  svg { display:block; width:100%; height:100%; overflow:visible; }
  figcaption { grid-column:2; }
  .period-cursor { position:absolute; top:0; bottom:0; width:1px; background:hsl(var(--muted-foreground)/.5); pointer-events:none; }
  .period-dot { position:absolute; width:10px; height:10px; margin:-5px; border-radius:50%; background:var(--chart); border:2px solid hsl(var(--card)); pointer-events:none; }
  .period-tooltip { position:absolute; z-index:5; top:8px; margin-left:12px; display:grid; gap:3px; padding:9px 11px; border:1px solid hsl(var(--border)); border-radius:6px; background:hsl(var(--card)); color:hsl(var(--foreground)); font-size:12px; white-space:nowrap; box-shadow:0 2px 10px #0002; pointer-events:none; }
  .period-tooltip.flip { transform:translateX(-100%); margin-left:-12px; }
  .period-tooltip strong { font-weight:600; }
  .period-tooltip span { color:hsl(var(--muted-foreground)); }
</style>
