// Runs before the first paint so a dark-theme reload does not flash light.
// The file name carries the first 8 hex digits of its SHA-256, because
// /assets/ is cached for a year; index-html.test.ts checks both.
(function () {
  try {
    var stored = localStorage.getItem("redgres-theme");
    var theme =
      stored === "dark" || stored === "light"
        ? stored
        : window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches
          ? "dark"
          : "light";
    document.documentElement.dataset.theme = theme;
    document.documentElement.style.colorScheme = theme;
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute("content", theme === "dark" ? "#0f1215" : "#f7f8fa");
    }
  } catch {
    // A browser that keeps nothing starts light.
  }
})();
