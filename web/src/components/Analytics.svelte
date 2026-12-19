<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Activity,
    ArrowDownToLine,
    ArrowUpFromLine,
    Cloud,
    Cpu,
    Eye,
    HardDrive,
    MemoryStick,
    Pin,
    Clock,
  } from 'lucide-svelte';
  import { api, type AnalyticsResponse } from '../lib/api';
  import { formatBytes, formatUptime } from '../lib/utils';

  let range = $state<'24h' | '7d' | '30d'>('24h');
  let data = $state<AnalyticsResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let loadSeq = 0;

  async function load() {
    const seq = ++loadSeq;
    loading = true;
    error = '';
    try {
      const res = await api.analytics(range);
      if (seq !== loadSeq) return;
      data = res;
    } catch (e) {
      if (seq !== loadSeq) return;
      error = e instanceof Error ? e.message : 'Failed to load analytics';
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  onMount(load);

  const totals = $derived.by(() => {
    if (!data) return { inBytes: 0, outBytes: 0, uploads: 0, downloads: 0, views: 0, errors: 0 };
    if (data.scope === 'personal' && data.totals) {
      return {
        inBytes: data.storage.total_bytes,
        outBytes: 0,
        uploads: data.totals.uploads,
        downloads: data.totals.downloads,
        views: data.totals.views,
        errors: 0,
      };
    }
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

  const maxTraffic = $derived(
    data ? Math.max(1, ...data.series.map((b) => Math.max(b.bytes_in, b.bytes_out))) : 1
  );
</script>

<div class="space-y-5">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <div>
      <h1 class="text-sm font-semibold">{data?.scope === 'personal' ? 'Personal Analytics' : 'Analytics & Monitoring'}</h1>
      <p class="text-xs text-muted-foreground">
        {data?.scope === 'personal' ? 'Logical storage and file activity for your account' : 'Observed directly by Claudy Go API'}
      </p>
    </div>
    {#if data?.scope !== 'personal'}
      <div class="inline-flex rounded-md border border-border bg-card p-0.5 text-xs">
        {#each [['24h', '24h'], ['7d', '7d'], ['30d', '30d']] as [val, label]}
          <button
            type="button"
            onclick={() => {
              range = val as '24h' | '7d' | '30d';
              load();
            }}
            class={`rounded px-2.5 py-1 transition-colors cursor-pointer ${
              range === val ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            {label}
          </button>
        {/each}
      </div>
    {/if}
  </div>

  {#if loading && !data}
    <div class="flex justify-center py-12">
      <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
    </div>
  {:else if error && !data}
    <div class="flex flex-col items-center gap-3 rounded-lg border border-destructive/40 bg-card p-6 text-center text-xs">
      <p class="text-destructive">{error}</p>
      <button
        type="button"
        onclick={load}
        class="inline-flex h-8 items-center rounded-md border border-border bg-background px-3 text-foreground hover:bg-accent cursor-pointer"
      >
        Retry
      </button>
    </div>
  {:else if data}
    {#if error}
      <div class="flex items-center justify-between gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
        <span>{error}</span>
        <button type="button" onclick={load} class="underline cursor-pointer">Retry</button>
      </div>
    {/if}
    <!-- Traffic summary -->
    {#if data.scope === 'personal'}
      <section class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><HardDrive class="h-3.5 w-3.5" /> Storage Used</span>
            <span class="font-mono">Logical</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{formatBytes(data.storage.total_bytes)}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><ArrowUpFromLine class="h-3.5 w-3.5" /> Active Files</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{data.storage.total_count}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><Eye class="h-3.5 w-3.5" /> Total Views</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{totals.views}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><ArrowDownToLine class="h-3.5 w-3.5" /> Total Downloads</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{totals.downloads}</div>
        </div>
      </section>
    {:else}
      <section class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><ArrowUpFromLine class="h-3.5 w-3.5" /> Traffic In</span>
            <span class="font-mono">{totals.uploads} up</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{formatBytes(totals.inBytes)}</div>
        </div>

        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><ArrowDownToLine class="h-3.5 w-3.5" /> Traffic Out</span>
            <span class="font-mono">{totals.downloads} dl</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{formatBytes(totals.outBytes)}</div>
        </div>

        <div class="rounded-lg border border-border bg-card p-3.5">
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span class="inline-flex items-center gap-1.5"><Eye class="h-3.5 w-3.5" /> Page Views</span>
            <span class="font-mono">{totals.errors} err</span>
          </div>
          <div class="mt-1.5 text-sm font-semibold font-mono">{totals.views}</div>
        </div>

        {#if data.system && data.system.uptime_seconds !== undefined}
          <div class="rounded-lg border border-border bg-card p-3.5">
            <div class="flex items-center justify-between text-xs text-muted-foreground">
              <span class="inline-flex items-center gap-1.5"><Activity class="h-3.5 w-3.5" /> Uptime</span>
              <span class="font-mono">Go {formatBytes(data.system.go_alloc_bytes)}</span>
            </div>
            <div class="mt-1.5 text-sm font-semibold font-mono">{formatUptime(data.system.uptime_seconds)}</div>
          </div>
        {/if}
      </section>
    {/if}

    <!-- Traffic Bar Chart (global admin only) -->
    {#if data.scope !== 'personal'}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="flex items-center justify-between text-xs">
        <span class="font-medium">Bandwidth ({range})</span>
        <div class="flex items-center gap-3 text-[11px] text-muted-foreground">
          <span class="inline-flex items-center gap-1"><span class="h-2 w-2 rounded-xs bg-foreground"></span> Out</span>
          <span class="inline-flex items-center gap-1"><span class="h-2 w-2 rounded-xs bg-muted-foreground/50"></span> In</span>
        </div>
      </div>

      {#if data.series.length === 0}
        <p class="py-6 text-center text-xs text-muted-foreground">No traffic recorded in this period yet.</p>
      {:else}
        <div class="flex h-28 items-end gap-1 pt-2">
          {#each data.series as b}
            <div class="flex flex-1 flex-col items-center justify-end gap-0.5 h-full" title={`Out: ${formatBytes(b.bytes_out)} | In: ${formatBytes(b.bytes_in)}`}>
              <div class="flex w-full items-end gap-px h-full">
                <div
                  class="flex-1 rounded-t-xs bg-foreground/85 transition-all"
                  style={`height: ${Math.max(2, Math.round((b.bytes_out / maxTraffic) * 100))}%`}
                ></div>
                <div
                  class="flex-1 rounded-t-xs bg-muted-foreground/40 transition-all"
                  style={`height: ${Math.max(2, Math.round((b.bytes_in / maxTraffic) * 100))}%`}
                ></div>
              </div>
            </div>
          {/each}
        </div>
      {/if}
      <p class="text-[11px] text-muted-foreground">{data.note}</p>
    </section>
    {/if}

    <!-- Storage Breakdown & System -->
    <section class="grid grid-cols-1 gap-3 md:grid-cols-2">
      <div class="rounded-lg border border-border bg-card p-4 space-y-2.5 text-xs">
        <h2 class="font-medium">{data.scope === 'personal' ? 'Personal Storage Breakdown (Logical)' : 'Storage Breakdown'}</h2>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 text-muted-foreground">
          {#if data.scope === 'personal'}
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span class="inline-flex items-center gap-1"><HardDrive class="h-3.5 w-3.5" /> Local (Logical)</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.local_bytes)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span class="inline-flex items-center gap-1"><Cloud class="h-3.5 w-3.5" /> Cloud (Logical)</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.oci_bytes)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span>Trash ({data.storage.trash_count || 0})</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.trash_bytes || 0)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span>Favorites</span>
              <span class="font-mono text-foreground">{data.storage.favorites_count || 0}</span>
            </div>
          {:else}
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span class="inline-flex items-center gap-1"><HardDrive class="h-3.5 w-3.5" /> Local Physical</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.local_physical_bytes)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span class="inline-flex items-center gap-1"><Cloud class="h-3.5 w-3.5" /> OCI Physical</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.oci_physical_bytes)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span>Logical Total</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.total_bytes)}</span>
            </div>
            <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
              <span>Thumbnails</span>
              <span class="font-mono text-foreground">{formatBytes(data.storage.thumb_bytes)}</span>
            </div>
          {/if}
          <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
            <span class="inline-flex items-center gap-1"><Pin class="h-3 w-3" /> Pinned ({data.storage.pinned_count})</span>
            <span class="font-mono text-foreground">{formatBytes(data.storage.pinned_bytes)}</span>
          </div>
          <div class="flex items-center justify-between rounded bg-muted/40 px-2.5 py-2">
            <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> Expiring 72h ({data.storage.expiring_soon_count})</span>
            <span class="font-mono text-foreground">{formatBytes(data.storage.expiring_soon_bytes)}</span>
          </div>
        </div>
        {#if Object.keys(data.storage.by_kind || {}).length > 0}
          <div class="pt-1 flex flex-wrap gap-1.5">
            {#each Object.entries(data.storage.by_kind) as [k, cnt]}
              <span class="rounded border border-border bg-muted/50 px-2 py-0.5 font-mono text-[11px]">
                {k}: {cnt} ({formatBytes(data.storage.by_kind_bytes?.[k] || 0)})
              </span>
            {/each}
          </div>
        {/if}
      </div>

      {#if data.system && data.system.cpu_cores !== undefined}
      <div class="rounded-lg border border-border bg-card p-4 space-y-2.5 text-xs">
        <h2 class="font-medium">Server Resources</h2>
        <div class="space-y-2 text-muted-foreground">
          <div class="flex items-center justify-between">
            <span class="inline-flex items-center gap-1.5"><Cpu class="h-3.5 w-3.5" /> CPU ({data.system.cpu_cores} vCPU)</span>
            <span class="font-mono text-foreground">{data.system.cpu_percent.toFixed(1)}%</span>
          </div>
          <div class="flex items-center justify-between">
            <span class="inline-flex items-center gap-1.5"><MemoryStick class="h-3.5 w-3.5" /> System RAM</span>
            <span class="font-mono text-foreground">{formatBytes(data.system.mem_used_bytes)} / {formatBytes(data.system.mem_total_bytes)} ({data.system.mem_percent.toFixed(0)}%)</span>
          </div>
          <div class="flex items-center justify-between">
            <span>Go Process Heap</span>
            <span class="font-mono text-foreground">{formatBytes(data.system.go_alloc_bytes)}</span>
          </div>
          <div class="flex items-center justify-between">
            <span>Disk Free / Total</span>
            <span class="font-mono text-foreground">{formatBytes(data.system.disk_free_bytes)} / {formatBytes(data.system.disk_total_bytes)}</span>
          </div>
          <div class="flex items-center justify-between">
            <span>Temp Resumable Uploads</span>
            <span class="font-mono text-foreground">{formatBytes(data.storage.temp_upload_bytes)}</span>
          </div>
        </div>
      </div>
      {/if}
    </section>

    <!-- Popular Files -->
    {#if data.top.length > 0}
      <section class="rounded-lg border border-border bg-card overflow-hidden">
        <div class="border-b border-border px-4 py-2.5 text-xs font-medium">Top Files</div>
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <tbody class="divide-y divide-border">
              {#each data.top as f}
                <tr class="hover:bg-muted/30">
                  <td class="px-4 py-2 max-w-[160px] sm:max-w-none truncate">
                    <a href={`/${f.id}`} class="font-medium hover:underline" title={f.original_name}>{f.original_name}</a>
                  </td>
                  <td class="px-3 py-2 font-mono text-muted-foreground whitespace-nowrap">{formatBytes(f.size)}</td>
                  <td class="px-3 py-2 font-mono text-muted-foreground whitespace-nowrap">{f.views} views</td>
                  <td class="px-4 py-2 text-right font-mono text-muted-foreground whitespace-nowrap">{f.downloads} dl</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}
  {/if}
</div>
