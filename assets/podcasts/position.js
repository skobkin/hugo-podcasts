// Where the recording of an episode page starts: links to a time, such as
// #t=1240.5. It works through the public methods of the player, or on the audio
// element alone if there is no player, and it keeps no state of the playback. If
// this script is missing or fails, listening goes on without it.
(function () {
  "use strict";
  const page = document.querySelector("[data-podcast-episode-page]");
  const audio = page && page.querySelector("section[data-podcast-audio] audio");
  if (!audio || audio.hasAttribute("data-podcast-position")) { // the script ran before
    return;
  }
  audio.setAttribute("data-podcast-position", "");
  const player = audio.closest("podcast-player");

  // The seconds of a fragment, or null if it is anything but one plain number.
  function parse(hash) {
    const match = /^#t=(\d+(?:\.\d+)?)$/.exec(hash);
    const seconds = match ? Number(match[1]) : NaN;
    return seconds <= Number.MAX_SAFE_INTEGER ? seconds : null;
  }

  function seek(seconds) {
    if (player && typeof player.seek === "function") {
      return player.seek(seconds);
    }
    audio.currentTime = seconds;
    return true;
  }

  // Whether something has chosen a position or played before this script ran. A
  // mere request to play has not: it may as well start at the right place.
  function begun() {
    return audio.played.length > 0 || audio.currentTime > 0 || audio.seeking || !!player && player.settled === false;
  }

  // --- Links to a time ------------------------------------------------------

  let recent = null; // the fragment followed last
  let recentAt = 0;

  // One step of the history can be reported by two events.
  function follow(hash) {
    const seconds = parse(hash);
    if (seconds === null || (hash === recent && performance.now() - recentAt < 100)) {
      return;
    }
    recent = hash;
    recentAt = performance.now();
    seek(seconds);
  }

  function listenToLinks() {
    window.addEventListener("hashchange", (event) => {
      // Of several quick changes only the last one counts.
      if (event.newURL === location.href) {
        follow(location.hash);
      }
    });
    // The browser reports no change for a link to the present fragment.
    document.addEventListener("click", (event) => {
      const link = event.target instanceof Element && event.target.closest("a[href]");
      if (!link || event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey ||
          link.href !== location.href || link.hasAttribute("download") || !/^(_self)?$/i.test(link.target)) {
        return;
      }
      follow(location.hash);
    });
    // A page that comes back as it was left keeps its position, unless it comes
    // back at another entry of the history.
    let left = null;
    window.addEventListener("pagehide", () => {
      left = location.hash;
    });
    window.addEventListener("pageshow", (event) => {
      if (event.persisted && location.hash !== left) {
        follow(location.hash);
      }
    });
  }

  // --- Start ----------------------------------------------------------------

  function start() {
    listenToLinks();
    const linked = parse(location.hash);
    if (linked !== null && !begun()) {
      seek(linked);
    }
  }

  start();
})();
