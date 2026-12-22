<script lang="ts">
  import { onMount } from 'svelte';
  import { Sun, Moon } from 'lucide-svelte';
  import { APPEARANCE_EVENT, ensureSystemThemeSync, setThemeMode } from '../lib/appearance';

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
  title={dark ? 'Switch to light mode' : 'Switch to dark mode'}
  aria-label="Toggle theme"
  class="inline-flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
>
  {#if dark}
    <Sun class="h-4 w-4" />
  {:else}
    <Moon class="h-4 w-4" />
  {/if}
</button>
