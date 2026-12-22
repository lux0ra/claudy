<script lang="ts">
  import { Globe } from 'lucide-svelte';
  import { i18n, setLocalePreference, t, type LocalePreference } from '../lib/i18n/index.svelte';

  let open = $state(false);

  const OPTIONS: Array<{ value: LocalePreference; labelKey: string }> = [
    { value: 'system', labelKey: 'lang.system' },
    { value: 'en', labelKey: 'lang.en' },
    { value: 'ru', labelKey: 'lang.ru' },
  ];

  async function pick(pref: LocalePreference) {
    open = false;
    await setLocalePreference(pref);
  }
</script>

<div class="relative">
  <button
    type="button"
    onclick={(e) => { e.stopPropagation(); open = !open; }}
    title={t('lang.label')}
    aria-label={t('lang.label')}
    aria-expanded={open}
    aria-haspopup="menu"
    class="inline-flex h-8 items-center gap-1 rounded-md px-2 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
  >
    <Globe class="h-3.5 w-3.5" />
    <span class="font-mono text-[11px] uppercase">{i18n.locale}</span>
  </button>

  {#if open}
    <div
      role="presentation"
      onclick={() => (open = false)}
      onkeydown={(e) => e.key === 'Escape' && (open = false)}
      class="fixed inset-0 z-40"
    ></div>
    <div
      role="menu"
      aria-label={t('lang.label')}
      class="absolute right-0 top-9 z-50 w-32 rounded-lg border border-border bg-card p-1 text-xs shadow-lg"
    >
      {#each OPTIONS as opt (opt.value)}
        <button
          type="button"
          role="menuitemradio"
          aria-checked={i18n.preference === opt.value}
          onclick={() => pick(opt.value)}
          class={`flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left transition-colors cursor-pointer ${
            i18n.preference === opt.value
              ? 'bg-accent text-foreground font-medium'
              : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground'
          }`}
        >
          <span>{t(opt.labelKey)}</span>
          {#if i18n.preference === opt.value}
            <span class="h-1.5 w-1.5 rounded-full bg-foreground"></span>
          {/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
