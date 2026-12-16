<script lang="ts">
  import { copyToClipboard } from '../lib/utils';
  import type { MathBlock } from '../lib/markdown';

  let {
    html,
    codeBlocks = [],
    mermaidBlocks = [],
    mathBlocks = [],
    truncated = false,
  }: {
    html: string;
    codeBlocks?: string[];
    mermaidBlocks?: string[];
    mathBlocks?: MathBlock[];
    truncated?: boolean;
  } = $props();

  let articleEl = $state<HTMLElement | null>(null);
  let themeTick = $state(0);

  // Observe light/dark theme toggle so Mermaid diagrams re-render in matching theme
  $effect(() => {
    const obs = new MutationObserver(() => {
      themeTick++;
    });
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  });

  // Delegate code block Copy button clicks
  $effect(() => {
    const el = articleEl;
    if (!el) return;
    const onClick = async (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      const btn = target?.closest<HTMLButtonElement>('button.md-code-copy');
      if (!btn) return;
      const idx = Number(btn.getAttribute('data-copy-idx'));
      if (Number.isNaN(idx) || idx < 0 || idx >= codeBlocks.length) return;
      const ok = await copyToClipboard(codeBlocks[idx]);
      if (ok) {
        btn.textContent = 'Copied';
        setTimeout(() => {
          btn.textContent = 'Copy';
        }, 1500);
      }
    };
    el.addEventListener('click', onClick);
    return () => el.removeEventListener('click', onClick);
  });

  // Lazy-load KaTeX ONLY when math expressions are present in the document
  $effect(() => {
    const el = articleEl;
    const blocks = mathBlocks;
    void html;
    if (!el || blocks.length === 0) return;

    let cancelled = false;
    (async () => {
      const [{ default: katex }] = await Promise.all([
        import('katex'),
        import('katex/dist/katex.min.css'),
      ]);
      if (cancelled || !el) return;

      const slots = el.querySelectorAll<HTMLElement>('[data-math-idx]');
      for (const slot of slots) {
        const idx = Number(slot.getAttribute('data-math-idx'));
        const item = blocks[idx];
        if (!item) continue;
        try {
          katex.render(item.tex, slot, {
            displayMode: item.display,
            trust: false,
            strict: 'ignore',
            throwOnError: true,
            maxSize: 10,
            maxExpand: 200,
            output: 'html',
          });
        } catch (err) {
          slot.textContent = `Math syntax error: ${err instanceof Error ? err.message : 'invalid expression'}`;
          slot.classList.add('md-error');
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  });

  // Lazy-load Mermaid ONLY when mermaid code blocks are present in the document
  $effect(() => {
    const el = articleEl;
    const blocks = mermaidBlocks;
    void html;
    void themeTick;
    if (!el || blocks.length === 0) return;

    let cancelled = false;
    (async () => {
      const { default: mermaid } = await import('mermaid');
      if (cancelled || !el) return;

      const isDark = document.documentElement.classList.contains('dark');
      mermaid.initialize({
        startOnLoad: false,
        securityLevel: 'strict',
        theme: isDark ? 'dark' : 'neutral',
        maxTextSize: 10_000,
        maxEdges: 100,
        flowchart: { htmlLabels: false },
      });

      const slots = el.querySelectorAll<HTMLElement>('[data-mermaid-idx]');
      for (const slot of slots) {
        if (cancelled) return;
        const idx = Number(slot.getAttribute('data-mermaid-idx'));
        const src = blocks[idx];
        if (!src) continue;
        try {
          const uid = `claudy-mmd-${idx}-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
          const { svg } = await mermaid.render(uid, src);
          if (cancelled) return;
          // Strict securityLevel + htmlLabels:false produces static SVG without interactive handlers
          slot.innerHTML = svg;
          slot.classList.remove('md-error');
        } catch (err) {
          if (cancelled) return;
          slot.textContent = `Mermaid syntax error: ${err instanceof Error ? err.message : 'invalid diagram'}`;
          slot.classList.add('md-error');
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  });
</script>

{#if truncated}
  <div class="mb-4 rounded-md border border-border bg-muted/60 px-3 py-2 text-xs text-muted-foreground">
    Document exceeds 300 KB — preview truncated for browser responsiveness. Switch to Source or download the original file to view the full document.
  </div>
{/if}

<article bind:this={articleEl} class="md-prose">
  {@html html}
</article>
