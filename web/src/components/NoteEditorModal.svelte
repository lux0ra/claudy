<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
    Bold,
    CheckSquare,
    Code,
    Code2,
    Columns2,
    Eye,
    Heading2,
    Italic,
    Link,
    List,
    Pencil,
    Quote,
    Strikethrough,
    Table,
    X,
  } from 'lucide-svelte';
  import MarkdownPreview from './MarkdownPreview.svelte';
  import { api, type FileItem } from '../lib/api';
  import type { RenderedMarkdown } from '../lib/markdown';
  import { t, tp, translateError } from '../lib/i18n/index.svelte';

  const DRAFT_KEY = 'claudy-note-draft';

  let {
    initialTitle = '',
    initialContent = '',
    initialLanguage = 'markdown',
    onClose,
    onCreated,
    onToast,
  }: {
    initialTitle?: string;
    initialContent?: string;
    initialLanguage?: string;
    onClose: () => void;
    onCreated: (item: FileItem) => void;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
  } = $props();

  let title = $state('');
  let content = $state('');
  let language = $state('markdown');
  let retentionDays = $state(30);
  let pinned = $state(false);
  let mode = $state<'edit' | 'preview' | 'split'>('split');
  let saving = $state(false);
  let uploadingImg = $state(false);
  let draftRestored = $state(false);

  let preview = $state<RenderedMarkdown | null>(null);
  let dialogEl = $state<HTMLDivElement | null>(null);
  let titleInputEl = $state<HTMLInputElement | null>(null);
  let textareaEl = $state<HTMLTextAreaElement | null>(null);
  let prevFocused: HTMLElement | null = null;
  let renderTimer: ReturnType<typeof setTimeout> | null = null;
  let draftTimer: ReturnType<typeof setTimeout> | null = null;

  function handleDialogKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key === 'Tab' && dialogEl) {
      const focusables = Array.from(
        dialogEl.querySelectorAll<HTMLElement>(
          'button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
        )
      ).filter((el) => el.offsetParent !== null);
      if (focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  }

  const isMarkdown = $derived(language === 'markdown');
  const lineCount = $derived(content ? content.split('\n').length : 0);
  const charCount = $derived(content.length);

  onMount(() => {
    prevFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (initialContent) {
      title = initialTitle;
      content = initialContent;
      language = initialLanguage || 'markdown';
    } else {
      try {
        const raw = localStorage.getItem(DRAFT_KEY);
        if (raw) {
          const d = JSON.parse(raw);
          if (d.content) {
            title = d.title || '';
            content = d.content || '';
            language = d.language || 'markdown';
            draftRestored = true;
          }
        }
      } catch {
        // ignore bad draft
      }
    }
    if (language !== 'markdown' || window.innerWidth < 640) {
      mode = 'edit';
    } else {
      schedulePreview();
    }
    requestAnimationFrame(() => {
      (titleInputEl ?? textareaEl)?.focus();
    });
    return () => {
      if (prevFocused && prevFocused.isConnected) {
        prevFocused.focus();
      }
    };
  });

  function scheduleDraftSave() {
    if (draftTimer) clearTimeout(draftTimer);
    draftTimer = setTimeout(() => {
      try {
        if (!content.trim() && !title.trim()) {
          localStorage.removeItem(DRAFT_KEY);
        } else {
          localStorage.setItem(DRAFT_KEY, JSON.stringify({ title, content, language }));
        }
      } catch {
        // ignore quota errors
      }
    }, 400);
  }

  function schedulePreview() {
    if (!isMarkdown || mode === 'edit') return;
    if (renderTimer) clearTimeout(renderTimer);
    renderTimer = setTimeout(async () => {
      const { renderMarkdown } = await import('../lib/markdown');
      preview = renderMarkdown(content);
    }, 180);
  }

  function onContentChange() {
    scheduleDraftSave();
    schedulePreview();
  }

  function setMode(next: 'edit' | 'preview' | 'split') {
    mode = next;
    if (next !== 'edit') schedulePreview();
  }

  function wrapSelection(before: string, after = before, placeholder = 'text') {
    const el = textareaEl;
    if (!el) return;
    const start = el.selectionStart;
    const end = el.selectionEnd;
    const sel = content.slice(start, end) || placeholder;
    content = content.slice(0, start) + before + sel + after + content.slice(end);
    onContentChange();
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + before.length, start + before.length + sel.length);
    });
  }

  function insertAtLineStart(prefix: string) {
    const el = textareaEl;
    if (!el) return;
    const start = el.selectionStart;
    const lineStart = content.lastIndexOf('\n', start - 1) + 1;
    content = content.slice(0, lineStart) + prefix + content.slice(lineStart);
    onContentChange();
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + prefix.length, start + prefix.length);
    });
  }

  function insertSnippet(snippet: string) {
    const el = textareaEl;
    if (!el) return;
    const start = el.selectionStart;
    const end = el.selectionEnd;
    content = content.slice(0, start) + snippet + content.slice(end);
    onContentChange();
    requestAnimationFrame(() => {
      el.focus();
      const pos = start + snippet.length;
      el.setSelectionRange(pos, pos);
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!isMarkdown) return;
    const mod = e.metaKey || e.ctrlKey;
    if (!mod) return;
    switch (e.key.toLowerCase()) {
      case 'b':
        e.preventDefault();
        wrapSelection('**', '**', 'bold');
        break;
      case 'i':
        e.preventDefault();
        wrapSelection('*', '*', 'italic');
        break;
      case 'e':
        e.preventDefault();
        wrapSelection('`', '`', 'code');
        break;
      case 'k':
        e.preventDefault();
        wrapSelection('[', '](https://)', 'link');
        break;
    }
  }

  async function handlePaste(e: ClipboardEvent) {
    const files = e.clipboardData?.files;
    if (!files || files.length === 0) return;
    const img = Array.from(files).find((f) => f.type.startsWith('image/'));
    if (!img) return;
    e.preventDefault();
    uploadingImg = true;
    try {
      const { promise } = api.uploadSmart(img, { retentionDays });
      const uploaded = await promise;
      insertSnippet(`![${uploaded.original_name}](${uploaded.url})`);
      onToast(t('common.copied'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      uploadingImg = false;
    }
  }

  function cancelPendingTimers() {
    if (draftTimer) {
      clearTimeout(draftTimer);
      draftTimer = null;
    }
    if (renderTimer) {
      clearTimeout(renderTimer);
      renderTimer = null;
    }
  }

  onDestroy(cancelPendingTimers);

  function clearDraft() {
    cancelPendingTimers();
    title = '';
    content = '';
    draftRestored = false;
    localStorage.removeItem(DRAFT_KEY);
    preview = null;
  }

  async function handleSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!content.trim() || saving) return;
    saving = true;
    try {
      const created = await api.createNote({
        title: title.trim(),
        content,
        language,
        retention_days: retentionDays,
        pinned,
      });
      cancelPendingTimers();
      localStorage.removeItem(DRAFT_KEY);
      onCreated(created);
    } catch (err) {
      onToast(translateError(err, 'note.saveFailed'), 'err');
    } finally {
      saving = false;
    }
  }
</script>

<div
  class="fixed inset-0 z-50 flex items-end sm:items-center justify-center bg-black/55 p-0 sm:p-5 backdrop-blur-md"
  onkeydown={handleDialogKeydown}
  role="presentation"
>
  <div
    bind:this={dialogEl}
    role="dialog"
    aria-modal="true"
    aria-labelledby="note-modal-title"
    tabindex="-1"
    class="flex h-[100dvh] sm:h-auto sm:max-h-[92vh] w-full max-w-5xl flex-col rounded-none sm:rounded-xl border-0 sm:border border-border bg-card shadow-xl overflow-hidden safe-top sm:pt-0 safe-bottom"
  >
    <!-- Header -->
    <div class="flex items-center justify-between border-b border-border px-4 py-3">
      <div class="flex items-center gap-2.5">
        <h2 id="note-modal-title" class="text-sm font-semibold">{isMarkdown ? t('note.markdownTitle') : t('note.textTitle')}</h2>
        {#if draftRestored}
          <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">{t('note.draftRestored')}</span>
          <button type="button" onclick={clearDraft} class="text-[11px] text-muted-foreground hover:text-foreground cursor-pointer">{t('common.clear')}</button>
        {/if}
        {#if uploadingImg}
          <span class="text-[11px] text-muted-foreground animate-pulse">{t('note.uploadingImage')}</span>
        {/if}
      </div>
      <button type="button" onclick={onClose} aria-label={t('common.close')} class="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <X class="h-4 w-4" />
      </button>
    </div>

    <form onsubmit={handleSubmit} class="flex min-h-0 flex-1 flex-col">
      <!-- Top Controls -->
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-muted/30 px-4 py-2.5 text-xs">
        <div class="flex flex-wrap items-center gap-2 flex-1 min-w-[200px]">
          <input
            bind:this={titleInputEl}
            type="text"
            bind:value={title}
            oninput={scheduleDraftSave}
            placeholder={isMarkdown ? t('note.titleMdPlaceholder') : t('note.titleTextPlaceholder')}
            class="h-8 flex-1 min-w-[160px] max-w-xs rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <select
            bind:value={language}
            onchange={() => {
              if (language !== 'markdown') mode = 'edit';
              else schedulePreview();
              scheduleDraftSave();
            }}
            class="h-8 rounded-md border border-border bg-background px-2 text-xs"
          >
            <option value="markdown">Markdown (.md)</option>
            <option value="plaintext">Plain text</option>
            <option value="go">Go</option>
            <option value="typescript">TypeScript</option>
            <option value="javascript">JavaScript</option>
            <option value="python">Python</option>
            <option value="rust">Rust</option>
            <option value="bash">Bash</option>
            <option value="json">JSON</option>
            <option value="yaml">YAML</option>
            <option value="sql">SQL</option>
            <option value="lua">Lua</option>
            <option value="html">HTML</option>
            <option value="css">CSS</option>
          </select>
          <select bind:value={retentionDays} class="h-8 rounded-md border border-border bg-background px-2 text-xs">
            <option value={1}>{t('time.hours24')}</option>
            <option value={7}>{t('time.days7')}</option>
            <option value={30}>{t('time.days30')}</option>
            <option value={90}>{t('time.days90')}</option>
            <option value={0}>{t('time.permanent')}</option>
          </select>
        </div>

        {#if isMarkdown}
          <div class="inline-flex rounded-md border border-border bg-background p-0.5">
            <button
              type="button"
              onclick={() => setMode('edit')}
              class={`inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] cursor-pointer ${
                mode === 'edit' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <Pencil class="h-3 w-3" /> {t('note.modeEdit')}
            </button>
            <button
              type="button"
              onclick={() => setMode('split')}
              class={`hidden sm:inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] cursor-pointer ${
                mode === 'split' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <Columns2 class="h-3 w-3" /> {t('note.modeSplit')}
            </button>
            <button
              type="button"
              onclick={() => setMode('preview')}
              class={`inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] cursor-pointer ${
                mode === 'preview' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <Eye class="h-3 w-3" /> {t('note.modePreview')}
            </button>
          </div>
        {/if}
      </div>

      <!-- Compact Markdown Formatting Toolbar -->
      {#if isMarkdown && mode !== 'preview'}
        <div class="flex flex-wrap items-center gap-0.5 border-b border-border bg-background px-3 py-1.5 text-muted-foreground">
          <button type="button" title={t('note.toolHeading')} onclick={() => insertAtLineStart('## ')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Heading2 class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolBold')} onclick={() => wrapSelection('**', '**', 'bold')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Bold class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolItalic')} onclick={() => wrapSelection('*', '*', 'italic')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Italic class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolStrike')} onclick={() => wrapSelection('~~', '~~', 'text')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Strikethrough class="h-3.5 w-3.5" /></button>
          <span class="mx-1 h-4 w-px bg-border"></span>
          <button type="button" title={t('note.toolCode')} onclick={() => wrapSelection('`', '`', 'code')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Code class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolCodeBlock')} onclick={() => insertSnippet('\n```go\n\n```\n')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Code2 class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolLink')} onclick={() => wrapSelection('[', '](https://)', 'link')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Link class="h-3.5 w-3.5" /></button>
          <span class="mx-1 h-4 w-px bg-border"></span>
          <button type="button" title={t('note.toolList')} onclick={() => insertAtLineStart('- ')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><List class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolTask')} onclick={() => insertAtLineStart('- [ ] ')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><CheckSquare class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolQuote')} onclick={() => insertAtLineStart('> ')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Quote class="h-3.5 w-3.5" /></button>
          <button type="button" title={t('note.toolTable')} onclick={() => insertSnippet('\n| Column 1 | Column 2 |\n| --- | --- |\n| Value 1 | Value 2 |\n')} class="rounded p-1.5 hover:bg-accent hover:text-foreground cursor-pointer"><Table class="h-3.5 w-3.5" /></button>
          <span class="ml-auto hidden sm:inline text-[11px] font-mono">{t('note.pasteHint')}</span>
        </div>
      {/if}

      <!-- Editor / Preview Panes -->
      <div class="grid min-h-0 flex-1 overflow-y-auto {isMarkdown && mode === 'split' ? 'grid-cols-1 sm:grid-cols-2 divide-y sm:divide-y-0 sm:divide-x divide-border' : 'grid-cols-1'}">
        {#if !isMarkdown || mode !== 'preview'}
          <textarea
            bind:this={textareaEl}
            bind:value={content}
            oninput={onContentChange}
            onkeydown={handleKeydown}
            onpaste={handlePaste}
            required
            placeholder={isMarkdown ? t('note.placeholderMd') : t('note.placeholderText')}
            class="h-full min-h-[120px] sm:min-h-[300px] w-full resize-none bg-background p-4 font-mono text-xs leading-relaxed text-foreground focus:outline-none"
          ></textarea>
        {/if}

        {#if isMarkdown && mode !== 'edit'}
          <div class="h-full min-h-[120px] overflow-y-auto bg-card p-5">
            {#if preview && content.trim()}
              <MarkdownPreview
                html={preview.html}
                codeBlocks={preview.codeBlocks}
                mermaidBlocks={preview.mermaidBlocks}
                mathBlocks={preview.mathBlocks}
                truncated={preview.truncated}
              />
            {:else}
              <p class="text-xs text-muted-foreground">{t('note.previewPlaceholder')}</p>
            {/if}
          </div>
        {/if}
      </div>

      <!-- Footer -->
      <div class="shrink-0 flex flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/30 px-4 py-2.5 text-xs">
        <div class="flex items-center gap-3 text-muted-foreground">
          <label class="inline-flex items-center gap-1.5 text-foreground cursor-pointer">
            <input type="checkbox" bind:checked={pinned} class="accent-foreground" />
            <span>{t('files.pin')}</span>
          </label>
          <span class="font-mono text-[11px]">{tp('plural.line', lineCount)} &middot; {tp('plural.char', charCount)}</span>
        </div>

        <div class="flex items-center gap-2">
          <button type="button" onclick={onClose} class="h-8 rounded-md border border-border bg-background px-3 hover:bg-accent cursor-pointer">
            {t('common.cancel')}
          </button>
          <button
            type="submit"
            disabled={saving || uploadingImg}
            class="h-8 rounded-md bg-foreground px-3.5 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {saving ? t('common.saving') : t('note.publishCopy')}
          </button>
        </div>
      </div>
    </form>
  </div>
</div>
