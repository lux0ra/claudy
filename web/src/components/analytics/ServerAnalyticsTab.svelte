<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Activity,
    AlertTriangle,
    ArrowDownToLine,
    ArrowUpFromLine,
    Clock,
    Cloud,
    Cpu,
    Download,
    Eye,
    HardDrive,
    MemoryStick,
  } from 'lucide-svelte';
  import { api, type AdminStats, type AnalyticsResponse, type TrafficBucket } from '../../lib/api';
  import { formatBytes, formatUptime } from '../../lib/utils';

  let { stats = null }: { stats?: AdminStats | null } = $props();

  let range = $state<'24h' | '7d' | '30d'>('24h');
  let loadedRange = $state<'24h' | '7d' | '30d'>('24h');
  let data = $state<AnalyticsResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let loadSeq = 0;
  let hoverIdx = $state<number | null>(null);

  async function load(targetRange: '24h' | '7d' | '30d' = range) {
    const seq = ++loadSeq;
    loading = true;
    error = '';
    try {
      const res = await api.analytics(targetRange, 'server');
      if (seq !== loadSeq) return;
      data = res;
      loadedRange = targetRange;
    } catch (e) {
      if (seq !== loadSeq) return;
      error = e instanceof Error ? e.message : 'Failed to load server analytics';
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  onMount(() => { load(range); });

  // Prefer live polled stats for host/process telemetry so CPU, RAM, and uptime stay fresh (F-08).
  const sys = $derived(stats?.system ?? data?.system ?? null);
  const storage = $derived(stats?.storage ?? data?.storage ?? null);

  const totals = $derived.by(() => {
    if (!data) return { inBytes: 0, outBytes: 0, uploads: 0, downloads: 0, views: 0, errors: 0 };
    return data.series.reduce(
      (acc, b) => ({
        inBytes: acc.inBytes + b.bytes_in,
        outBytes: acc.outBytes + b.bytes_out,
        uploads: acc.uploads + b.uploads,
        downloads: acc.downloads + b.downloads,
        views: acc.views + b.views,
        errors: acc.errors + b.errors,
      }),
      { inBytes: 0, outBytes: 0, uploads: 0, downloads: 0, views: 0, errors: 0 }
    );
  });

  // Bandwidth SVG geometry (no heavy charting library, handles 0, 1, or N buckets cleanly).
  const W = 720;
  const H = 180;
  const PAD_L = 54;
  const PAD_R = 14;
  const PAD_T = 14;
  const PAD_B = 26;
  const plotW = W - PAD_L - PAD_R;
  const plotH = H - PAD_T - PAD_B;

  const series = $derived<TrafficBucket[]>(data?.series ?? []);
  const maxVal = $derived(Math.max(1, ...series.map((b) => Math.max(b.bytes_in, b.bytes_out))));

  function xFor(i: number): number {
    if (series.length <= 1) return PAD_L + plotW / 2;
    return PAD_L + (i / (series.length - 1)) * plotW;
  }

  function yFor(v: number): number {
    return PAD_T + plotH - (v / maxVal) * plotH;
  }

  const inPath = $derived(
    series.length >= 2
      ? series.map((b, i) => `${i === 0 ? 'M' : 'L'}${xFor(i).toFixed(1)},${yFor(b.bytes_in).toFixed(1)}`).join(' ')
      : ''
  );

  const outPath = $derived(
    series.length >= 2
      ? series.map((b, i) => `${i === 0 ? 'M' : 'L'}${xFor(i).toFixed(1)},${yFor(b.bytes_out).toFixed(1)}`).join(' ')
      : ''
  );

  function fmtBucketTime(ts: number): string {
    const d = new Date(ts * 1000);
    if (loadedRange === '24h') {
      return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    }
    return d.toLocaleDateString([], { month: 'short', day: 'numeric', hour: '2-digit' });
  }

  const xTicks = $derived.by(() => {
    if (series.length === 0) return [] as Array<{ i: number; label: string }>;
    if (series.length === 1) return [{ i: 0, label: fmtBucketTime(series[0].bucket_ts) }];
    const count = Math.min(5, series.length);
    const out: Array<{ i: number; label: string }> = [];
    for (let k = 0; k < count; k++) {
      const idx = Math.round((k / (count - 1)) * (series.length - 1));
      out.push({ i: idx, label: fmtBucketTime(series[idx].bucket_ts) });
    }
    return out;
  });

  const localPct = $derived(
    storage && storage.local_limit_bytes > 0
      ? Math.min(100, Math.round((storage.local_physical_bytes / storage.local_limit_bytes) * 100))
      : 0
  );
</script>

<div class="space-y-5 text-xs">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <p class="text-[11px] text-muted-foreground">
      System resources, Claudy runtime metrics, physical storage, and observed API traffic.
    </p>
    <div class="inline-flex rounded-md border border-border bg-card p-0.5 text-xs">
      {#each [['24h', '24h'], ['7d', '7d'], ['30d', '30d']] as [val, label]}
        <button
          type="button"
          onclick={() => { range = val as '24h' | '7d' | '30d'; load(range); }}
          class={`rounded px-2.5 py-1 transition-colors cursor-pointer ${
            range === val ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          {label}
        </button>
      {/each}
    </div>
  </div>

  {#if loading && !data}
    <div class="flex justify-center py-12">
      <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
    </div>
  {:else if error && !data}
    <div class="rounded-lg border border-destructive/40 bg-card p-5 text-center space-y-2">
      <p class="text-destructive">{error}</p>
      <button type="button" onclick={() => load(range)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">Retry</button>
    </div>
  {:else}
    {#if error && data}
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3.5 py-2 text-xs text-destructive">
        <span>Showing {loadedRange} data — failed to load {range}: {error}</span>
        <button type="button" onclick={() => load(range)} class="h-7 rounded-md border border-destructive/40 bg-card px-2.5 text-foreground hover:bg-accent cursor-pointer">Retry</button>
      </div>
    {/if}
    <!-- 1. System Resources vs Claudy Process (strictly separated metrics) -->
    {#if sys}
      <div class="grid gap-3 lg:grid-cols-2">
        <section class="rounded-lg border border-border bg-card p-4 space-y-3">
          <div class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">Host System</div>
          <div class="grid grid-cols-2 gap-3">
            <div class="space-y-1">
              <div class="flex items-center gap-1.5 text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><Cpu class="h-3.5 w-3.5" /> CPU</span>
                <span class="font-mono text-[11px]">{sys.cpu_cores} vCPU</span>
              </div>
              {#if sys.cpu_available}
                <div class="font-mono text-sm font-semibold">{sys.cpu_percent.toFixed(1)}%</div>
                <div class="h-1 w-full overflow-hidden rounded-full bg-muted">
                  <div class="h-full bg-foreground" style={`width: ${Math.min(100, sys.cpu_percent)}%`}></div>
                </div>
              {:else}
                <div class="font-mono text-sm text-muted-foreground">Unavailable</div>
                <div class="text-[10px] text-muted-foreground">Host /proc/stat not present</div>
              {/if}
            </div>

            <div class="space-y-1">
              <div class="flex items-center gap-1.5 text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><MemoryStick class="h-3.5 w-3.5" /> System RAM</span>
                {#if sys.mem_available}
                  <span class="font-mono text-[11px]">{sys.mem_percent.toFixed(0)}%</span>
                {/if}
              </div>
              {#if sys.mem_available}
                <div class="font-mono text-sm font-semibold">
                  {formatBytes(sys.mem_used_bytes)} <span class="text-[11px] font-normal text-muted-foreground">/ {formatBytes(sys.mem_total_bytes)}</span>
                </div>
                <div class="h-1 w-full overflow-hidden rounded-full bg-muted">
                  <div class="h-full bg-foreground" style={`width: ${Math.min(100, sys.mem_percent)}%`}></div>
                </div>
              {:else}
                <div class="font-mono text-sm text-muted-foreground">Unavailable</div>
                <div class="text-[10px] text-muted-foreground">Host /proc/meminfo not present</div>
              {/if}
            </div>
          </div>
        </section>

        <section class="rounded-lg border border-border bg-card p-4 space-y-3">
          <div class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">Claudy Process</div>
          <div class="grid grid-cols-3 gap-3">
            <div class="space-y-1">
              <div class="text-[11px] text-muted-foreground">Process RSS</div>
              {#if sys.process_rss_available}
                <div class="font-mono text-sm font-semibold">{formatBytes(sys.process_rss_bytes ?? 0)}</div>
              {:else}
                <div class="font-mono text-sm text-muted-foreground">Unavailable</div>
              {/if}
              <div class="text-[10px] text-muted-foreground">Resident memory</div>
            </div>
            <div class="space-y-1">
              <div class="text-[11px] text-muted-foreground">Go Process Heap</div>
              <div class="font-mono text-sm font-semibold">{formatBytes(sys.go_alloc_bytes)}</div>
              <div class="text-[10px] text-muted-foreground">Live Go objects</div>
            </div>
            <div class="space-y-1">
              <div class="inline-flex items-center gap-1 text-[11px] text-muted-foreground"><Clock class="h-3 w-3" /> Uptime</div>
              <div class="font-mono text-sm font-semibold">{formatUptime(sys.uptime_seconds)}</div>
              <div class="text-[10px] text-muted-foreground">Since start</div>
            </div>
          </div>
        </section>
      </div>
    {/if}

    <!-- 2. Physical Storage -->
    {#if storage}
      <section class="rounded-lg border border-border bg-card p-4">
        <div class="grid grid-cols-2 gap-x-6 gap-y-5 lg:flex lg:justify-between">
        <div class="min-w-0 lg:w-[22%]">
          <div class="flex items-center gap-2 text-muted-foreground">
            <span class="inline-flex min-w-0 items-center gap-1.5 truncate"><HardDrive class="h-3.5 w-3.5 shrink-0" /> Local SSD (Physical)</span>
            <span class="shrink-0 font-mono">{storage.local_count}</span>
          </div>
          <div class="mt-1 font-mono text-sm font-semibold">
            {formatBytes(storage.local_physical_bytes)}
            <span class="text-[11px] font-normal text-muted-foreground"> / {formatBytes(storage.local_limit_bytes)}</span>
          </div>
          <div class="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-muted">
            <div class="h-full bg-foreground" style={`width: ${localPct}%`}></div>
          </div>
        </div>

        <div class="min-w-0 lg:w-[22%]">
          <div class="flex items-center gap-2 text-muted-foreground">
            <span class="inline-flex min-w-0 items-center gap-1.5 truncate"><Cloud class="h-3.5 w-3.5 shrink-0" /> Object Storage</span>
            <span class="shrink-0 font-mono">{storage.oci_count}</span>
          </div>
          <div class="mt-1 font-mono text-sm font-semibold">{formatBytes(storage.oci_physical_bytes)}</div>
          <div class="mt-1 text-[11px] text-muted-foreground">{storage.oci_enabled ? 'Cloud connected' : 'Local Only'}</div>
        </div>

        <div class="min-w-0 lg:w-[22%]">
          <div class="text-muted-foreground">Total Physical</div>
          <div class="mt-1 font-mono text-sm font-semibold">{formatBytes(storage.total_physical_bytes)}</div>
          <div class="mt-1 text-[11px] text-muted-foreground">Logical: {formatBytes(storage.total_bytes)} (deduped)</div>
        </div>

        <div class="min-w-0 lg:w-[22%]">
          <div class="text-muted-foreground">Trash &amp; Pinned</div>
          <div class="mt-1 font-mono text-sm font-semibold">{formatBytes(storage.trash_bytes ?? 0)}</div>
          <div class="mt-1 text-[11px] text-muted-foreground">{storage.trash_count ?? 0} in Trash &middot; {storage.pinned_count} pinned</div>
        </div>
        </div>
      </section>
    {/if}

    <!-- 3. Observed Traffic Summary + Rebuilt Bandwidth Chart -->
    <section class="rounded-lg border border-border bg-card p-4 space-y-6">
      <div class="grid grid-cols-2 gap-x-6 gap-y-5 lg:flex lg:justify-between">
      <div class="min-w-0 lg:w-[22%]">
        <div class="flex items-center gap-2 text-muted-foreground">
          <span class="min-w-0 truncate">Traffic In ({loadedRange})</span>
          <ArrowDownToLine class="h-3.5 w-3.5 shrink-0" />
        </div>
        <div class="mt-1 font-mono text-sm font-semibold">{formatBytes(totals.inBytes)}</div>
        <div class="mt-0.5 font-mono text-[11px] text-muted-foreground">{totals.uploads} uploads</div>
      </div>

      <div class="min-w-0 lg:w-[22%]">
        <div class="flex items-center gap-2 text-muted-foreground">
          <span class="min-w-0 truncate">Traffic Out ({loadedRange})</span>
          <ArrowUpFromLine class="h-3.5 w-3.5 shrink-0" />
        </div>
        <div class="mt-1 font-mono text-sm font-semibold">{formatBytes(totals.outBytes)}</div>
        <div class="mt-0.5 font-mono text-[11px] text-muted-foreground">{totals.downloads} downloads &middot; {totals.views} views</div>
      </div>

      <div class="min-w-0 lg:w-[22%]">
        <div class="flex items-center gap-2 text-muted-foreground">
          <span class="min-w-0 truncate">API Errors ({loadedRange})</span>
          <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
        </div>
        <div class="mt-1 font-mono text-sm font-semibold">{totals.errors}</div>
        <div class="mt-0.5 text-[11px] text-muted-foreground">Observed 5xx/upload errors</div>
      </div>

      <div class="min-w-0 lg:w-[22%]">
        <div class="flex items-center gap-2 text-muted-foreground">
          <span class="min-w-0 truncate">Data Points</span>
          <Activity class="h-3.5 w-3.5 shrink-0" />
        </div>
        <div class="mt-1 font-mono text-sm font-semibold">{series.length}</div>
        <div class="mt-0.5 text-[11px] text-muted-foreground">Hourly buckets</div>
      </div>
      </div>
      <div class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="font-medium">Bandwidth ({loadedRange})</div>
        <div class="flex items-center gap-4 text-[11px] text-muted-foreground">
          <span class="inline-flex items-center gap-1.5">
            <span class="h-2 w-2 rounded-full bg-foreground"></span> Traffic Out
          </span>
          <span class="inline-flex items-center gap-1.5">
            <span class="h-2 w-2 rounded-full border border-foreground bg-background"></span> Traffic In
          </span>
        </div>
      </div>

      {#if series.length === 0}
        <div class="flex h-36 items-center justify-center rounded-md border border-dashed border-border text-[11px] text-muted-foreground">
          No traffic recorded in the selected {loadedRange} window.
        </div>
      {:else}
        <div class="relative">
          <svg
            viewBox={`0 0 ${W} ${H}`}
            class="h-44 w-full overflow-visible text-foreground"
            role="img"
            aria-label={`Bandwidth chart for ${loadedRange}`}
            onmouseleave={() => (hoverIdx = null)}
          >
            <!-- Horizontal gridlines + Y labels -->
            {#each [0, 0.5, 1] as frac}
              {@const y = PAD_T + plotH * (1 - frac)}
              <line x1={PAD_L} y1={y} x2={W - PAD_R} y2={y} stroke="currentColor" stroke-opacity="0.1" stroke-dasharray="2 3" />
              <text x={PAD_L - 8} y={y + 3} text-anchor="end" class="fill-muted-foreground font-mono text-[9px]">
                {formatBytes(Math.round(maxVal * frac))}
              </text>
            {/each}

            <!-- Lines (only when >= 2 points so a single point never draws a misleading filled area) -->
            {#if outPath}
              <path d={outPath} fill="none" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round" />
            {/if}
            {#if inPath}
              <path d={inPath} fill="none" stroke="currentColor" stroke-opacity="0.55" stroke-width="1.5" stroke-dasharray="4 3" stroke-linejoin="round" stroke-linecap="round" />
            {/if}

            <!-- Single-point or hovered point markers -->
            {#each series as b, i}
              {@const cx = xFor(i)}
              {@const isHov = hoverIdx === i}
              {#if series.length === 1 || isHov}
                {#if isHov}
                  <line x1={cx} y1={PAD_T} x2={cx} y2={PAD_T + plotH} stroke="currentColor" stroke-opacity="0.2" />
                {/if}
                <circle cx={cx} cy={yFor(b.bytes_out)} r={isHov ? 4 : 3.5} fill="currentColor" />
                <circle cx={cx} cy={yFor(b.bytes_in)} r={isHov ? 4 : 3.5} class="fill-card stroke-foreground" stroke-width="1.5" />
              {/if}
              <!-- Invisible hover hit strip -->
              <rect
                role="presentation"
                x={cx - Math.max(8, plotW / Math.max(2, series.length * 2))}
                y={PAD_T}
                width={Math.max(16, plotW / Math.max(1, series.length))}
                height={plotH}
                fill="transparent"
                onmouseenter={() => (hoverIdx = i)}
              />
            {/each}

            <!-- X axis time labels -->
            {#each xTicks as t}
              <text x={xFor(t.i)} y={H - 6} text-anchor="middle" class="fill-muted-foreground font-mono text-[9px]">
                {t.label}
              </text>
            {/each}
          </svg>

          {#if hoverIdx !== null && series[hoverIdx]}
            {@const b = series[hoverIdx]}
            <div class="mt-2 flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-background px-3 py-1.5 inset-surface font-mono text-[11px]">
              <span class="text-muted-foreground">{new Date(b.bucket_ts * 1000).toLocaleString()}</span>
              <div class="flex flex-wrap items-center gap-3">
                <span>Out: <strong class="text-foreground">{formatBytes(b.bytes_out)}</strong></span>
                <span>In: <strong class="text-foreground">{formatBytes(b.bytes_in)}</strong></span>
                <span class="text-muted-foreground">{b.uploads} up &middot; {b.downloads} dl &middot; {b.views} views</span>
              </div>
            </div>
          {/if}
        </div>
      {/if}

      {#if data?.note}
        <p class="text-[11px] text-muted-foreground">{data.note}</p>
      {/if}
      </div>
    </section>

    <!-- Global Top Files -->
    {#if data && data.top.length > 0}
      <section class="rounded-lg border border-border bg-card p-4 space-y-3">
        <div class="font-medium">Top Files (Server-wide)</div>
        <div class="divide-y divide-border rounded-md border border-border inset-surface">
          {#each data.top as f (f.id)}
            <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
              <div class="min-w-0 flex-1">
                <div class="truncate font-medium">{f.original_name || f.filename}</div>
                <div class="font-mono text-[10px] text-muted-foreground">{f.id} &middot; {formatBytes(f.size)}</div>
              </div>
              <div class="flex items-center gap-3 font-mono text-[11px] text-muted-foreground">
                <span class="inline-flex items-center gap-1"><Eye class="h-3 w-3" /> {f.views}</span>
                <span class="inline-flex items-center gap-1"><Download class="h-3 w-3" /> {f.downloads}</span>
              </div>
            </div>
          {/each}
        </div>
      </section>
    {/if}
  {/if}
</div>
