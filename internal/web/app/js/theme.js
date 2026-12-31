// Sets the theme before the page is drawn, so a light window never flashes dark. core/theme.js keeps it from then on.
(() => {
  let choice = 'system'
  try { choice = JSON.parse(localStorage.getItem('icebath.theme') ?? '"system"') } catch { /* The system's theme it is. */ }
  document.documentElement.dataset.theme = choice === 'dark' || choice === 'light' ? choice : matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
})()
