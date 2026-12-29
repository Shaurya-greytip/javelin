// Runs before first paint so the window never flashes the wrong theme.
(() => {
  const dark = matchMedia('(prefers-color-scheme: dark)');
  const apply = () => { document.documentElement.dataset.theme = localStorage.theme || (dark.matches ? 'dark' : 'light'); };
  dark.addEventListener('change', apply);
  window.toggleTheme = () => { localStorage.theme = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark'; apply(); };
  apply();
})();
