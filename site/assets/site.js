(function () {
  "use strict";

  // Copies the command beside the button. Without this file every command can still be selected.
  document.querySelectorAll("[data-copy]").forEach(function (button) {
    button.hidden = false;
    button.addEventListener("click", function () {
      var text = document.getElementById(button.getAttribute("data-copy")).textContent.trim();
      navigator.clipboard.writeText(text).then(
        function () {
          say(button, "Copied");
        },
        function () {
          say(button, "Not copied");
        },
      );
    });
  });

  function say(button, word) {
    button.textContent = word;
    window.clearTimeout(button.back);
    button.back = window.setTimeout(function () {
      button.textContent = "Copy";
    }, 2000);
  }

  // A picture opens in the colours that the page has now.
  document.querySelectorAll("a.shot").forEach(function (link) {
    link.addEventListener("click", function () {
      var dark = window.matchMedia("(prefers-color-scheme: dark)").matches;
      link.href = link.href.replace(/-(light|dark)\.webp$/, dark ? "-dark.webp" : "-light.webp");
    });
  });
})();
