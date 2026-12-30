// The copy button of the follow instructions. It is shown only where the
// browser can copy. Without this script the handle is there to select.
(function () {
  "use strict";
  if (!navigator.clipboard || typeof navigator.clipboard.writeText !== "function") {
    return;
  }
  document.querySelectorAll("[data-podcast-follow]").forEach(function (section) {
    var button = section.querySelector("[data-podcast-copy]");
    var handle = section.querySelector("[data-podcast-handle]");
    var status = section.querySelector("[role=status]");
    if (!button || !handle || !status) {
      return;
    }
    var timer;
    // Emptied first, so that the same message is announced again.
    function announce(message) {
      clearTimeout(timer);
      status.textContent = "";
      timer = setTimeout(function () {
        status.textContent = message;
      }, 100);
    }
    function failed() {
      announce(button.getAttribute("data-podcast-failed"));
    }
    button.addEventListener("click", function () {
      try {
        navigator.clipboard.writeText(handle.textContent).then(function () {
          announce(button.getAttribute("data-podcast-copied"));
        }, failed);
      } catch (error) {
        failed();
      }
    });
    button.hidden = false;
  });
})();
