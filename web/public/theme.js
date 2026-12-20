(function () {
  const stored = localStorage.getItem('claudy-theme') || localStorage.getItem('luxora-theme');
  const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
  const isDark = stored === 'dark' || (!stored && prefersDark);
  if (isDark) {
    document.documentElement.classList.add('dark');
  }
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', isDark ? '#030303' : '#fafafa');
})();
