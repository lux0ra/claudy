<script lang="ts">
  let { size = 18 }: { size?: number } = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  <path d="M8.5 18h8.75a3.75 3.75 0 0 0 .75-7.42A5.5 5.5 0 0 0 7.3 9.05 4.25 4.25 0 0 0 8.5 18Z" />
  <circle cx="8.75" cy="14" r="1" fill="currentColor" stroke="none" />
</svg>
