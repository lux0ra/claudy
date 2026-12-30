<script lang="ts">
  import { onMount } from 'svelte';
  import { fade } from 'svelte/transition';
  import { contentMotion } from '../lib/content-motion';
  import {
    ChevronLeft,
    ChevronRight,
    Clock,
    Download,
    File as FileIcon,
    FileArchive,
    FileCode2,
    FileText,
    FileWarning,
    Film,
    Folder,
    Images,
    LayoutGrid,
    List,
    Lock,
    Music,
    QrCode,
    X,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import MarkdownPreview from './MarkdownPreview.svelte';
  import LoadingSkeleton from './LoadingSkeleton.svelte';
  import QrCodeModal from './QrCodeModal.svelte';
  import { api, type FileItem, type PublicShareResponse } from '../lib/api';
  import type { RenderedMarkdown } from '../lib/markdown';
  import { formatBytes, formatDate, t, tp, translateError } from '../lib/i18n/index.svelte';

  let { key }: { key: string } = $props();

  let data = $state<PublicShareResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let password = $state('');
  let unlocking = $state(false);
  let unlockError = $state('');

  let textContent = $state('');
  let mdRendered = $state<RenderedMarkdown | null>(null);
  let previewFile = $state<FileItem | null>(null);
  let qrOpen = $state(false);
  let folderView = $state<'gallery' | 'grid' | 'list'>('grid');
  let userPickedView = $state(false);
  let loadSeq = 0;
  let touchStartX = 0;
  let touchStartY = 0;
  let touchEligible = false;

  const folderFiles = $derived(data?.files || []);
  const previewIndex = $derived(previewFile ? folderFiles.findIndex((x) => x.id === previewFile!.id) : -1);

  $effect(() => {
    if (previewFile) {
      document.body.style.overflow = 'hidden';
      return () => {
        document.body.style.overflow = '';
      };
    }
  });

  function stepPreview(delta: number) {
    if (previewIndex < 0 || folderFiles.length < 2) return;
    const next = (previewIndex + delta + folderFiles.length) % folderFiles.length;
    previewFile = folderFiles[next];
  }

  function onLightboxTouchStart(e: TouchEvent) {
    const tgt = e.target as HTMLElement | null;
    if (e.touches.length !== 1 || tgt?.closest('video, audio, button, a')) {
      touchEligible = false;
      return;
    }
    touchEligible = true;
    touchStartX = e.touches[0].clientX;
    touchStartY = e.touches[0].clientY;
  }

  function onLightboxTouchEnd(e: TouchEvent) {
    if (!touchEligible || e.changedTouches.length !== 1) return;
    touchEligible = false;
    const dx = e.changedTouches[0].clientX - touchStartX;
    const dy = e.changedTouches[0].clientY - touchStartY;
    if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy) * 1.5) {
      stepPreview(dx < 0 ? 1 : -1);
    }
  }

  function onWindowKeydown(e: KeyboardEvent) {
    if (!previewFile) return;
    const tgt = e.target as HTMLElement | null;
    const inMedia = tgt?.tagName === 'VIDEO' || tgt?.tagName === 'AUDIO';
    if (e.key === 'Escape') {
      previewFile = null;
    } else if (e.key === 'ArrowLeft' && !inMedia) {
      e.preventDefault();
      stepPreview(-1);
    } else if (e.key === 'ArrowRight' && !inMedia) {
      e.preventDefault();
      stepPreview(1);
    }
  }

  async function load(folderId = '') {
    const seq = ++loadSeq;
    loading = true;
    error = '';
    previewFile = null;
    textContent = '';
    mdRendered = null;
    try {
      const res = await api.getPublicShare(key, folderId);
      if (seq !== loadSeq) return;
      data = res;
      if (data.locked) {
        document.title = `${t('share.protectedTitle')} — Claudy`;
      } else if (data.target_type === 'file' && data.file) {
        document.title = `${data.file.original_name} — Claudy`;
        const f = data.file;
        const isOneTime = (data.max_downloads ?? 0) === 1;
        const isMd = f.ext === 'md' || f.ext === 'markdown' || f.language === 'markdown';
        if (!isOneTime && (isMd || f.kind === 'text' || f.kind === 'code' || f.is_note) && data.text_url) {
          const tRes = await fetch(data.text_url, { credentials: 'same-origin' });
          if (seq !== loadSeq) return;
          if (tRes.ok) {
            textContent = await tRes.text();
            if (isMd) {
              const { renderMarkdown } = await import('../lib/markdown');
              if (seq !== loadSeq) return;
              mdRendered = renderMarkdown(textContent);
            }
          }
        }
      } else if (data.target_type === 'folder' && data.folder) {
        document.title = `${data.folder.name} — Claudy`;
        if (!userPickedView) {
          const files = data.files || [];
          const mediaCount = files.filter((x) => x.kind === 'image' || x.kind === 'video').length;
          folderView = files.length > 0 && mediaCount * 2 >= files.length ? 'gallery' : 'grid';
        }
      }
    } catch (e) {
      if (seq === loadSeq) error = translateError(e, 'share.linkInvalid');
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  async function handleUnlock(e: SubmitEvent) {
    e.preventDefault();
    if (!password || unlocking) return;
    unlocking = true;
    unlockError = '';
    try {
      await api.unlockPublicShare(key, password);
      password = '';
      await load();
    } catch (err) {
      unlockError = translateError(err, 'share.incorrectPassword');
    } finally {
      unlocking = false;
    }
  }

  onMount(() => {
    load();
    window.addEventListener('keydown', onWindowKeydown);
    return () => window.removeEventListener('keydown', onWindowKeydown);
  });
</script>

<div class="min-h-screen flex flex-col bg-background text-foreground">
  <header class="sticky top-0 z-20 glass-header">
    <div class="mx-auto flex h-13 max-w-6xl items-center justify-between gap-3 px-4">
      <div class="flex min-w-0 items-center gap-2.5">
        <a href="/" class="flex items-center gap-2 text-sm font-semibold tracking-tight text-foreground shrink-0">
          <Logo size={18} />
          <span>Claudy</span>
        </a>
        {#if data && !data.locked}
          <span class="text-border">/</span>
          <span class="truncate text-xs text-muted-foreground font-mono">
            {data.target_type === 'file' ? data.file?.original_name : data.root_folder?.name}
          </span>
        {/if}
      </div>

      <div class="flex items-center gap-1.5 shrink-0">
        {#if data && !data.locked}
          <button
            type="button"
            onclick={() => (qrOpen = true)}
            title={t('qr.show')}
            aria-label={t('qr.show')}
            class="inline-flex h-8 w-8 items-center justify-center rounded-md border border-border bg-card text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <QrCode class="h-3.5 w-3.5" />
          </button>
        {/if}
        {#if data && !data.locked && data.target_type === 'file' && data.download_url && data.file}
          <a
            href={`${data.download_url}?download=1`}
            download={data.file.original_name}
            class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90"
          >
            <Download class="h-3.5 w-3.5" />
            <span>{t('common.download')}</span>
          </a>
        {:else if data && !data.locked && data.target_type === 'folder' && data.root_folder}
          <a
            href={`/api/shares/${encodeURIComponent(key)}/zip`}
            download={`${data.root_folder.name}.zip`}
            class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90"
          >
            <Download class="h-3.5 w-3.5" />
            <span>{t('files.downloadZip')}</span>
          </a>
        {/if}
        <LanguageToggle />
        <ThemeToggle />
      </div>
    </div>
  </header>

  <main class="flex-1 flex flex-col items-center p-4 sm:p-6">
    {#if loading}
      <LoadingSkeleton variant="viewer" />
    {:else if error || !data}
      <div class="my-auto flex max-w-sm flex-col items-center gap-3 rounded-xl border border-border bg-card p-8 text-center">
        <FileWarning class="h-8 w-8 text-muted-foreground" />
        <h1 class="text-base font-medium">{t('share.linkUnavailable')}</h1>
        <p class="text-xs text-muted-foreground">{error || t('share.linkInvalid')}</p>
      </div>
    {:else if data.locked}
      <div class="my-auto w-full max-w-xs rounded-xl border border-border bg-card p-6 shadow-xs space-y-4">
        <div class="flex items-center gap-2.5">
          <div class="flex h-8 w-8 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
            <Lock class="h-4 w-4" />
          </div>
          <div>
            <h1 class="text-sm font-semibold">{t('share.protectedLink')}</h1>
            <p class="text-xs text-muted-foreground">{t('share.enterPassword')}</p>
          </div>
        </div>
        <form onsubmit={handleUnlock} class="flex flex-col gap-3">
          <input
            type="password"
            bind:value={password}
            placeholder={t('share.passwordPlaceholder')}
            required
            class="h-9 w-full rounded-md border border-border bg-background px-3 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          {#if unlockError}
            <p class="text-xs text-destructive">{unlockError}</p>
          {/if}
          <button
            type="submit"
            disabled={unlocking}
            class="h-9 w-full rounded-md bg-foreground text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {unlocking ? t('share.checking') : t('share.unlock')}
          </button>
        </form>
      </div>
    {:else if data.target_type === 'file' && data.file}
      {@const f = data.file}
      {@const isOneTime = (data.max_downloads ?? 0) === 1}
      {@const isLimited = (data.max_downloads ?? 0) > 0}
      <div class="w-full max-w-5xl flex flex-col gap-4">
        {#if isLimited}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-8 sm:p-10 text-center">
            <div class="flex h-12 w-12 items-center justify-center rounded-xl border border-border bg-muted text-muted-foreground">
              <Download class="h-6 w-6" />
            </div>
            <div class="space-y-1">
              <h1 class="text-base page-title text-foreground break-all">{f.original_name}</h1>
              <p class="text-xs text-muted-foreground">
                {formatBytes(f.size)} &middot; {f.mime_type}
              </p>
              <p class="text-[11px] text-muted-foreground">
                {isOneTime
                  ? t('share.oneTimeHint')
                  : t('share.downloadsUsed', { used: data.download_count ?? 0, max: data.max_downloads ?? 0 })}
              </p>
            </div>
            <a
              href={`${data.download_url}?download=1`}
              download={f.original_name}
              class="inline-flex h-9 items-center gap-2 rounded-md bg-foreground px-4 text-xs font-medium text-background hover:opacity-90"
            >
              <Download class="h-3.5 w-3.5" />
              <span>{isOneTime ? t('share.downloadOneTime') : t('share.downloadFile')}</span>
            </a>
          </div>
        {:else if f.kind === 'image'}
          <div class="flex items-center justify-center overflow-hidden surface-panel min-h-[240px] max-h-[76vh]">
            <img src={data.download_url} alt={f.original_name} class="max-h-[76vh] w-auto max-w-full object-contain" />
          </div>
        {:else if f.kind === 'video'}
          <div class="flex items-center justify-center overflow-hidden rounded-lg border border-border bg-background min-h-[240px] max-h-[76vh]">
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={data.download_url} controls playsinline preload="metadata" class="max-h-[76vh] w-full object-contain"></video>
          </div>
        {:else if f.kind === 'audio'}
          <div class="flex flex-col items-center gap-4 surface-panel p-8">
            <p class="section-title text-base">{f.original_name}</p>
            <audio src={data.download_url} controls preload="metadata" class="w-full max-w-lg"></audio>
          </div>
        {:else if mdRendered}
          <div class="surface-panel px-5 py-6 sm:px-8 sm:py-7">
            <MarkdownPreview
              html={mdRendered.html}
              codeBlocks={mdRendered.codeBlocks}
              mermaidBlocks={mdRendered.mermaidBlocks}
              mathBlocks={mdRendered.mathBlocks}
              truncated={mdRendered.truncated}
            />
          </div>
        {:else if textContent}
          <pre class="max-h-[72vh] overflow-auto rounded-xl border border-border bg-card p-4 font-mono text-xs leading-relaxed">{textContent}</pre>
        {:else}
          <div class="flex flex-col items-center gap-4 rounded-xl border border-border bg-card p-10 text-center">
            <FileIcon class="h-8 w-8 text-muted-foreground" />
            <div>
              <h1 class="text-base page-title text-foreground">{f.original_name}</h1>
              <p class="mt-1 text-xs text-muted-foreground">{formatBytes(f.size)} &middot; {f.mime_type}</p>
            </div>
            <a
              href={`${data.download_url}?download=1`}
              download={f.original_name}
              class="inline-flex h-9 items-center gap-2 rounded-md bg-foreground px-4 text-xs font-medium text-background hover:opacity-90"
            >
              <Download class="h-3.5 w-3.5" />
              <span>{t('common.download')}</span>
            </a>
          </div>
        {/if}

        <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-4 py-2.5 text-xs text-muted-foreground">
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
            <span class="font-mono text-foreground">{formatBytes(f.size)}</span>
            <span>{formatDate(f.uploaded_at)}</span>
            {#if data.expires_at}
              <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> {t('share.linkExpires', { date: formatDate(data.expires_at) })}</span>
            {/if}
          </div>
          {#if data.label}
            <span class="text-foreground">{data.label}</span>
          {/if}
        </div>
      </div>
    {:else if data.target_type === 'folder'}
      <div class="w-full max-w-6xl space-y-4">
        <!-- Breadcrumbs & meta -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <nav class="flex items-center gap-1 overflow-x-auto no-scrollbar whitespace-nowrap text-xs text-muted-foreground">
            {#each data.breadcrumbs || [] as bc, idx (bc.id)}
              {#if idx > 0}<ChevronRight class="h-3.5 w-3.5 shrink-0 opacity-50" />{/if}
              <button
                type="button"
                onclick={() => load(bc.id)}
                class={`shrink-0 rounded px-1.5 py-1 hover:bg-accent hover:text-foreground cursor-pointer ${
                  bc.id === data.folder?.id ? 'font-medium text-foreground' : ''
                }`}
              >
                {bc.name}
              </button>
            {/each}
          </nav>
          <div class="flex items-center gap-2.5 text-[11px] font-mono text-muted-foreground">
            <span>{tp('plural.file', data.total ?? 0)}</span>
            {#if data.expires_at}
              <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> {formatDate(data.expires_at)}</span>
            {/if}
            {#if (data.files || []).length > 0}
              <div class="inline-flex rounded-md border border-border bg-background p-0.5 font-sans">
                {#each [
                  { id: 'gallery', label: t('share.viewGallery'), icon: Images },
                  { id: 'grid', label: t('share.viewGrid'), icon: LayoutGrid },
                  { id: 'list', label: t('share.viewList'), icon: List },
                ] as mode (mode.id)}
                  {@const Icon = mode.icon}
                  <button
                    type="button"
                    title={mode.label}
                    aria-label={mode.label}
                    onclick={() => { folderView = mode.id as 'gallery' | 'grid' | 'list'; userPickedView = true; }}
                    class={`inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] transition-colors cursor-pointer ${
                      folderView === mode.id
                        ? 'bg-foreground text-background font-medium'
                        : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Icon class="h-3 w-3" />
                    <span class="hidden sm:inline">{mode.label}</span>
                  </button>
                {/each}
              </div>
            {/if}
          </div>
        </div>

        <!-- Subfolders -->
        {#if (data.folders || []).length > 0}
          <section class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each data.folders || [] as sf (sf.id)}
              <button
                type="button"
                onclick={() => load(sf.id)}
                class="flex items-center gap-2.5 rounded-lg border border-border bg-card px-3 py-2.5 text-left text-xs hover:border-muted-foreground/50 cursor-pointer"
              >
                <Folder class="h-4 w-4 shrink-0 text-muted-foreground" />
                <div class="min-w-0">
                  <div class="truncate font-medium text-foreground">{sf.name}</div>
                  <div class="font-mono text-[10px] text-muted-foreground">
                    {tp('plural.file', sf.file_count)}{sf.subfolder_count > 0 ? ` · ${tp('plural.folder', sf.subfolder_count)}` : ''}
                  </div>
                </div>
              </button>
            {/each}
          </section>
        {/if}

        <!-- Files -->
        <div use:contentMotion={{ key: JSON.stringify([data.folder?.id || '', folderView]) }}>
        {#if (data.files || []).length === 0}
          <div class="rounded-lg border border-border bg-card py-12 text-center text-xs text-muted-foreground">
            {t('share.emptyFolder')}
          </div>
        {:else if folderView === 'gallery'}
          <section class="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4">
            {#each data.files || [] as f (f.id)}
              <article class="group relative aspect-square overflow-hidden rounded-lg border border-border/70 bg-muted">
                <button
                  type="button"
                  onclick={() => (previewFile = f)}
                  class="flex h-full w-full items-center justify-center cursor-pointer overflow-hidden"
                >
                  {#if f.thumb_url}
                    <img src={f.thumb_url} alt={f.original_name} loading="lazy" decoding="async" class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-[1.03]" />
                  {:else if f.kind === 'image'}
                    <img src={f.raw_url} alt={f.original_name} loading="lazy" decoding="async" class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-[1.03]" />
                  {:else if f.kind === 'video'}
                    <Film class="h-8 w-8 text-muted-foreground" />
                  {:else if f.kind === 'audio'}
                    <Music class="h-8 w-8 text-muted-foreground" />
                  {:else if f.kind === 'code' || f.kind === 'text' || f.is_note}
                    <FileCode2 class="h-8 w-8 text-muted-foreground" />
                  {:else if f.kind === 'archive'}
                    <FileArchive class="h-8 w-8 text-muted-foreground" />
                  {:else if f.kind === 'pdf'}
                    <FileText class="h-8 w-8 text-muted-foreground" />
                  {:else}
                    <FileIcon class="h-8 w-8 text-muted-foreground" />
                  {/if}
                </button>
                <div class="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/35 to-transparent p-2.5 opacity-100 sm:opacity-0 transition-opacity duration-200 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
                  <div class="flex items-end justify-between gap-2 text-white">
                    <div class="min-w-0">
                      <p class="truncate text-xs font-medium">{f.original_name}</p>
                      <p class="font-mono text-[10px] text-white/75">{formatBytes(f.size)}</p>
                    </div>
                    <a
                      href={`${f.raw_url}?download=1`}
                      download={f.original_name}
                      title={t('common.download')}
                      class="pointer-events-auto rounded bg-white/15 p-1.5 text-white hover:bg-white/30 shrink-0"
                    >
                      <Download class="h-3.5 w-3.5" />
                    </a>
                  </div>
                </div>
              </article>
            {/each}
          </section>
        {:else if folderView === 'list'}
          <section class="divide-y divide-border surface-panel overflow-hidden">
            {#each data.files || [] as f (f.id)}
              <div class="flex items-center justify-between gap-3 px-3.5 py-2.5 text-xs hover:bg-accent/50 transition-colors">
                <button
                  type="button"
                  onclick={() => (previewFile = f)}
                  class="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer"
                >
                  <div class="flex h-9 w-9 shrink-0 items-center justify-center overflow-hidden rounded border border-border bg-muted">
                    {#if f.thumb_url}
                      <img src={f.thumb_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                    {:else if f.kind === 'image'}
                      <img src={f.raw_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                    {:else if f.kind === 'video'}
                      <Film class="h-4 w-4 text-muted-foreground" />
                    {:else if f.kind === 'audio'}
                      <Music class="h-4 w-4 text-muted-foreground" />
                    {:else if f.kind === 'archive'}
                      <FileArchive class="h-4 w-4 text-muted-foreground" />
                    {:else if f.kind === 'pdf'}
                      <FileText class="h-4 w-4 text-muted-foreground" />
                    {:else}
                      <FileIcon class="h-4 w-4 text-muted-foreground" />
                    {/if}
                  </div>
                  <div class="min-w-0">
                    <p class="truncate font-medium text-foreground">{f.original_name}</p>
                    <p class="font-mono text-[10px] text-muted-foreground">{formatBytes(f.size)} &middot; {formatDate(f.uploaded_at)}</p>
                  </div>
                </button>
                <a
                  href={`${f.raw_url}?download=1`}
                  download={f.original_name}
                  title={t('common.download')}
                  class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground shrink-0"
                >
                  <Download class="h-3.5 w-3.5" />
                </a>
              </div>
            {/each}
          </section>
        {:else}
          <section class="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each data.files || [] as f (f.id)}
              <article class="rounded-lg border border-border bg-card overflow-hidden">
                <button
                  type="button"
                  onclick={() => (previewFile = f)}
                  class="flex aspect-video w-full items-center justify-center bg-muted cursor-pointer overflow-hidden"
                >
                  {#if f.thumb_url}
                    <img src={f.thumb_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                  {:else if f.kind === 'image'}
                    <img src={f.raw_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                  {:else if f.kind === 'video'}
                    <Film class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'audio'}
                    <Music class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'code' || f.kind === 'text' || f.is_note}
                    <FileCode2 class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'archive'}
                    <FileArchive class="h-7 w-7 text-muted-foreground" />
                  {:else if f.kind === 'pdf'}
                    <FileText class="h-7 w-7 text-muted-foreground" />
                  {:else}
                    <FileIcon class="h-7 w-7 text-muted-foreground" />
                  {/if}
                </button>
                <div class="p-3 flex items-center justify-between gap-2 text-xs">
                  <div class="min-w-0">
                    <p class="truncate font-medium text-foreground" title={f.original_name}>{f.original_name}</p>
                    <p class="font-mono text-[10px] text-muted-foreground">{formatBytes(f.size)}</p>
                  </div>
                  <a
                    href={`${f.raw_url}?download=1`}
                    download={f.original_name}
                    title={t('common.download')}
                    class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground shrink-0"
                  >
                    <Download class="h-3.5 w-3.5" />
                  </a>
                </div>
              </article>
            {/each}
          </section>
        {/if}
        </div>
      </div>
    {/if}
  </main>
  <Footer />
</div>

{#if previewFile}
  <div
    role="presentation"
    transition:fade={{ duration: 150 }}
    onclick={() => (previewFile = null)}
    onkeydown={(e) => e.key === 'Escape' && (previewFile = null)}
    ontouchstart={onLightboxTouchStart}
    ontouchend={onLightboxTouchEnd}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/85 p-3 sm:p-6 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="share-lightbox-title"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (previewFile = null)}
      class="relative w-full max-w-5xl max-h-[92dvh] flex flex-col rounded-xl border border-border bg-card overflow-hidden shadow-2xl"
    >
      <div class="flex items-center justify-between gap-2 border-b border-border px-4 py-2.5 text-xs">
        <div class="flex min-w-0 items-center gap-2">
          <span id="share-lightbox-title" class="truncate font-medium">{previewFile.original_name}</span>
          {#if folderFiles.length > 1 && previewIndex >= 0}
            <span class="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
              {previewIndex + 1} / {folderFiles.length}
            </span>
          {/if}
        </div>
        <div class="flex items-center gap-1.5 shrink-0">
          <a
            href={`${previewFile.raw_url}?download=1`}
            download={previewFile.original_name}
            class="inline-flex h-7 items-center gap-1 rounded bg-foreground px-2.5 text-[11px] font-medium text-background"
          >
            <Download class="h-3 w-3" /> {t('common.download')}
          </a>
          <button
            type="button"
            onclick={() => (previewFile = null)}
            aria-label={t('common.close')}
            class="inline-flex h-7 w-7 items-center justify-center rounded text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <X class="h-4 w-4" />
          </button>
        </div>
      </div>
      <div class="relative flex-1 overflow-auto flex items-center justify-center bg-background p-4 min-h-[260px]">
        {#if folderFiles.length > 1}
          <button
            type="button"
            onclick={() => stepPreview(-1)}
            aria-label={t('share.prevItem')}
            class="absolute left-3 top-1/2 z-10 -translate-y-1/2 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border bg-card/85 text-foreground backdrop-blur hover:bg-accent cursor-pointer"
          >
            <ChevronLeft class="h-4 w-4" />
          </button>
          <button
            type="button"
            onclick={() => stepPreview(1)}
            aria-label={t('share.nextItem')}
            class="absolute right-3 top-1/2 z-10 -translate-y-1/2 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border bg-card/85 text-foreground backdrop-blur hover:bg-accent cursor-pointer"
          >
            <ChevronRight class="h-4 w-4" />
          </button>
        {/if}
        {#key previewFile.id}
          {#if previewFile.kind === 'image'}
            <img src={previewFile.raw_url} alt={previewFile.original_name} class="max-h-[76dvh] max-w-full object-contain" />
          {:else if previewFile.kind === 'video'}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={previewFile.raw_url} controls playsinline class="max-h-[76dvh] max-w-full"></video>
          {:else if previewFile.kind === 'audio'}
            <audio src={previewFile.raw_url} controls class="w-full max-w-md"></audio>
          {:else}
            <div class="py-10 text-center space-y-3 text-xs text-muted-foreground">
              <p>{previewFile.mime_type} &middot; {formatBytes(previewFile.size)}</p>
              <a
                href={`${previewFile.raw_url}?download=1`}
                download={previewFile.original_name}
                class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background"
              >
                <Download class="h-3.5 w-3.5" /> {t('share.downloadFile')}
              </a>
            </div>
          {/if}
        {/key}
      </div>
    </div>
  </div>
{/if}

{#if qrOpen && data && !data.locked}
  <QrCodeModal
    url={window.location.href}
    title={data.target_type === 'file' ? (data.file?.original_name || '') : (data.root_folder?.name || '')}
    onClose={() => (qrOpen = false)}
  />
{/if}
