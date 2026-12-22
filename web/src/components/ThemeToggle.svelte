<script lang="ts">
  import { onMount } from 'svelte';
  import { Sun, Moon } from 'lucide-svelte';
  import { APPEARANCE_EVENT, ensureSystemThemeSync, setThemeMode } from '../lib/appearance';
  import { t } from '../lib/i18n/index.svelte';

  let dark = $state(document.documentElement.classList.contains('dark'));

  onMount(() => {
    ensureSystemThemeSync();
    const sync = () => {
      dark = document.documentElement.classList.contains('dark');
    };
    window.addEventListener(APPEARANCE_EVENT, sync);
    return () => window.removeEventListener(APPEARANCE_EVENT, sync);
  });

  function toggle() {
    dark = setThemeMode(dark ? 'light' : 'dark');
  }
</script>

<button
  type="button"
  onclick={toggle}
  title={dark ? t('theme.toLight') : t('theme.toDark')}
  aria-label={t('theme.toggle')}
  class="inline-flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
>
  {#if dark}
    <Sun class="h-4 w-4" />
  {:else}
    <Moon class="h-4 w-4" />
  {/if}
</button>
