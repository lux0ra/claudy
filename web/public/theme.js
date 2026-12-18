(function () {
  const stored = localStorage.getItem('claudy-theme') || localStorage.getItem('luxora-theme');
  const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
  if (stored === 'dark' || (!stored && prefersDark)) {
    document.documentElement.classList.add('dark');
  }
})();
