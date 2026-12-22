<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type ServerInfo } from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';

  let info = $state<ServerInfo | null>(null);

  onMount(async () => {
    try {
      info = await api.info();
    } catch {
      // non-critical footer
    }
  });
</script>

<footer class="mt-auto bg-background py-3 px-4 text-center text-[11px] text-muted-foreground">
  <span class="font-medium text-foreground/80">Claudy</span>
  {#if info?.version}
    <span class="font-mono"> v{info.version}</span>
  {/if}
  <span> &middot; {t('footer.license')}</span>
  {#if info?.source_url}
    <span> &middot; </span>
    <a
      href={info.source_url}
      target="_blank"
      rel="noopener noreferrer"
      class="underline underline-offset-2 hover:text-foreground transition-colors"
    >
      {t('footer.sourceCode')}
    </a>
  {/if}
</footer>
