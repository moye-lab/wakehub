// 在首屏渲染前应用主题，避免深/浅色闪烁。必须是同步的外部脚本：
// CSP 的 script-src 'self' 不允许内联脚本。
;(function () {
  try {
    var saved = localStorage.getItem('wakehub_theme') || 'dark'
    var dark = saved === 'dark' || (saved === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches)
    document.documentElement.classList.toggle('dark', dark)
    document.documentElement.dataset.theme = dark ? 'dark' : 'light'
    var meta = document.querySelector('meta[name="theme-color"]')
    if (meta) meta.setAttribute('content', dark ? '#141a20' : '#ffffff')
  } catch (_) {
    /* 默认深色主题 */
  }
})()
