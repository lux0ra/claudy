<script lang="ts">
  import { fade } from 'svelte/transition';
  import { Check, Copy, Download, QrCode, X } from 'lucide-svelte';
  import { generateQR, qrToSvgPath, qrToSvgString } from '../lib/qr';
  import { copyToClipboard } from '../lib/utils';
  import { t } from '../lib/i18n/index.svelte';

  let {
    url,
    title = '',
    onClose,
  }: {
    url: string;
    title?: string;
    onClose: () => void;
  } = $props();

  let copied = $state(false);

  const qrSvg = $derived.by(() => {
    try {
      return qrToSvgPath(generateQR(url), 4);
    } catch {
      return null;
    }
  });

  async function copyUrl() {
    if (await copyToClipboard(url)) {
      copied = true;
      setTimeout(() => (copied = false), 1800);
    }
  }

  function downloadSvg() {
    try {
      const svg = qrToSvgString(url, 4);
      const blob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' });
      const objUrl = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = objUrl;
      a.download = `${(title || 'claudy-qr').replace(/[^a-zA-Z0-9._-]+/g, '_')}.svg`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      setTimeout(() => URL.revokeObjectURL(objUrl), 500);
    } catch {
      // ignore
    }
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
    }
  }
</script>

<svelte:window onkeydown={onKeydown} />

<div
  role="presentation"
  transition:fade={{ duration: 160 }}
  onclick={onClose}
  class="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4 backdrop-blur-md"
>
  <div
    role="dialog"
    aria-modal="true"
    aria-label={t('qr.title')}
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => e.stopPropagation()}
    class="w-full max-w-[300px] rounded-xl border border-border bg-card p-5 space-y-4 text-xs"
  >
    <div class="flex items-center justify-between gap-2">
      <div class="flex min-w-0 items-center gap-2">
        <QrCode class="h-4 w-4 shrink-0 text-muted-foreground" />
        <span class="truncate text-sm font-semibold text-foreground">{title || t('qr.title')}</span>
      </div>
      <button
        type="button"
        onclick={onClose}
        aria-label={t('common.close')}
        class="rounded-md p-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
      >
        <X class="h-4 w-4" />
      </button>
    </div>

    {#if qrSvg}
      <div class="mx-auto aspect-square w-full max-w-[220px] overflow-hidden rounded-xl bg-white p-2 border border-border/40">
        <svg viewBox={qrSvg.viewBox} class="h-full w-full" shape-rendering="crispEdges" role="img" aria-label={t('qr.title')}>
          <rect width="100%" height="100%" fill="#ffffff" />
          <path d={qrSvg.path} fill="#000000" />
        </svg>
      </div>
    {:else}
      <div class="rounded-lg bg-muted p-4 text-center text-muted-foreground">{t('qr.tooLong')}</div>
    {/if}

    <p class="truncate text-center font-mono text-[11px] text-muted-foreground" title={url}>{url}</p>

    <div class="grid grid-cols-2 gap-2">
      <button
        type="button"
        onclick={copyUrl}
        class="inline-flex h-8.5 items-center justify-center gap-1.5 rounded-lg border border-border bg-background px-2.5 text-xs font-medium text-foreground hover:bg-accent cursor-pointer"
      >
        {#if copied}
          <Check class="h-3.5 w-3.5 text-emerald-500 claudy-icon-pop" />
          <span>{t('common.copied')}</span>
        {:else}
          <Copy class="h-3.5 w-3.5 text-muted-foreground" />
          <span>{t('common.copy')}</span>
        {/if}
      </button>
      <button
        type="button"
        disabled={!qrSvg}
        onclick={downloadSvg}
        class="inline-flex h-8.5 items-center justify-center gap-1.5 rounded-lg bg-foreground px-2.5 text-xs font-medium text-background hover:opacity-90 disabled:opacity-40 cursor-pointer"
      >
        <Download class="h-3.5 w-3.5" />
        <span>{t('qr.downloadSvg')}</span>
      </button>
    </div>
  </div>
</div>
