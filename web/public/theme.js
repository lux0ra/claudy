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
      root.dataset.oled = '1';
      root.style.setProperty('--bg', '#000000');
      root.style.setProperty('--card', '#090909');
      root.style.setProperty('--border', '#1B1B1B');
      root.style.setProperty('--card-border', '#161616');
      themeColor = '#000000';
    }
  }

  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', themeColor);

  try {
    var pref = localStorage.getItem('claudy-locale');
    var lang = 'en';
    if (pref === 'ru' || pref === 'en') {
      lang = pref;
    } else if (navigator.languages && navigator.languages.length) {
      for (var i = 0; i < navigator.languages.length; i++) {
        var l = String(navigator.languages[i] || '').toLowerCase();
        if (l === 'ru' || l.indexOf('ru-') === 0) { lang = 'ru'; break; }
        if (l === 'en' || l.indexOf('en-') === 0) { lang = 'en'; break; }
      }
    } else if (navigator.language && String(navigator.language).toLowerCase().indexOf('ru') === 0) {
      lang = 'ru';
    }
    root.lang = lang;
  } catch (_) {}
})();
