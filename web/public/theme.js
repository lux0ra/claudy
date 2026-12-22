(function () {
  var stored = localStorage.getItem('claudy-theme') || localStorage.getItem('luxora-theme');
  var prefersDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
  var isDark = stored === 'dark' || ((!stored || stored === 'system') && prefersDark);
  var root = document.documentElement;
  var themeColor = '#fafafa';

  if (isDark) {
    root.classList.add('dark');
    themeColor = '#030303';
    var raw = localStorage.getItem('claudy-dark-appearance');
    var isOled = raw === 'oled';
    if (!isOled && raw && raw[0] === '{') {
      try { isOled = JSON.parse(raw).preset === 'oled'; } catch (_) {}
    }
    if (isOled) {
      root.style.setProperty('--bg', '#000000');
      root.style.setProperty('--card', '#090909');
      root.style.setProperty('--border', '#1B1B1B');
      root.style.setProperty('--card-border', '#1B1B1B');
      themeColor = '#000000';
    }
  }

  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', themeColor);
})();
