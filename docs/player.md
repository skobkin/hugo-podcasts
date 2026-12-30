# Player

An episode page has the browser's own audio control and a link to the file. With
[`podcasts/head.html`](pages.md#minimal-integration) in the theme, a script adds
the module's controls to the same audio element. It needs no framework, no other
host and no server.

## What the listener gets

| Control | What it does |
|---|---|
| Play, Pause | "Play again" after the end, "Try again" after a failure. |
| Back 15 seconds, forward 30 seconds | Stops at the start and at the end. |
| Speed | 0.5× to 2×. |
| Mute and volume | Where the system leaves the volume to the hardware, as iOS does, only the mute button. |
| Position | Drag, tap or use the keyboard. The playback moves when the handle is released. Escape cancels. |

Keys on the position:

| Key | Moves by |
|---|---|
| Arrow keys | 5 seconds |
| Shift and an arrow key | 1 second |
| Page Up, Page Down | 60 seconds |
| Home, End | To the start or the end |

There are no shortcuts for the whole page. While the position has the focus and
the recording plays, a screen reader is not told each new time. It reads the time
when the control gets the focus and after each key.

**Compact view.** Once playback has started, the controls move to the bottom of
the window while the full player is out of view, and back when it returns. They are
the same controls, so the focus, the position and the speed stay. The volume is
only in the full player. A low window, such as one that is zoomed in, has a
shorter view. "Show full player" scrolls back to it.

**Time.** Nothing is loaded before the listener starts playback, so the length is
first the `duration` of the front matter, if there is one. The length of the
file replaces it once the browser knows it.

**Problems.** A message says that the recording is loading, did not load or cannot
be played. A server without [byte ranges](hosting.md#what-the-server-must-do)
allows only positions that are loaded, or none, and so does a stream without a
length. The player then stays where it is and says so. If a position chosen before
loading turns out to be one of the others, playback starts at the beginning with
the same message. Firefox can allow only loaded positions for a while after the
connection broke. The player never tries again by itself. "Try again" continues at
the same position. The link to the file always stays.

## If something is missing

| Missing | Result |
|---|---|
| JavaScript, or a browser without custom elements | The browser's control |
| The script or the player's style sheet | The browser's control |
| `podcasts/head.html` in the theme | The browser's control |
| `<podcast-player>`, in a site's copy of an older `audio.html` | The browser's control |

A style sheet that arrives only after the page has loaded counts as missing.

The script removes the browser's control only when its own controls are ready.
Playback that has started before continues.

## Fit it into a theme

The player uses the font of the site and the
[properties of the pages](pages.md#appearance). These are its own. Set them on
`.podcast` or above it:

| Property | Default | Sets |
|---|---|---|
| `--podcast-player` | `compact` | `full`: no compact view. `none`: the browser's control. |
| `--podcast-player-background`, `--podcast-player-color` | `Canvas`, `CanvasText` | Colours of the compact view. |
| `--podcast-player-offset` | `0px` | Distance of the compact view from the bottom. |
| `--podcast-player-layer` | `10` | Its `z-index`. |

`Canvas` and `CanvasText` are the browser's own colours. They follow
`color-scheme`, so a dark theme should either state `color-scheme: dark` or set
both colours.

While the compact view is shown:

- `<podcast-player>` has the attribute `data-podcast-compact`.
- `--podcast-player-space` on the root element is the height of the view with the
  offset. The style sheet adds this space to the end of the page and to
  `scroll-padding-block-end`, so that the view covers neither the last lines nor
  a link that receives the focus. Use it to move a floating button of your own.

A bar of the theme at the bottom of the window needs an offset:

```css
.podcast {
  --podcast-player-offset: 3.5rem;
}
```

No compact view, here only in wide windows:

```css
@media (min-width: 60rem) {
  .podcast {
    --podcast-player: full;
  }
}
```

The player reads `--podcast-player` when the page has loaded, and again for the
compact view each time the full player leaves the window.

The compact view needs `position: fixed` relative to the window. If an element
around the episode has `transform`, `filter`, `contain` or similar, the full player
stays where it is. On phones with rounded corners, the view keeps to the safe area
if the page's viewport has `viewport-fit=cover`.

Your own `assets/podcasts/player.css` must set `--podcast-player` to `compact` or
`full`. Without this the script assumes that the style is missing.

To change the controls, override `layouts/_partials/podcasts/player.html`. The
script needs the parts `play`, `seek`, `elapsed`, `total` and `status` in
`data-podcast-player`; you can leave out the others. The distances are in
`data-podcast-skip` and the speeds in the options, so changing them needs no
script.

### Keep the browser's control

Set `--podcast-player: none`. To load no script and style either, override the
partial that adds them. Create `layouts/_partials/podcasts/player-head.html` in
your site with only a comment:

```go-html-template
{{- /* No player of the module. */ -}}
```

## Languages

The texts are [interface strings](pages.md#interface-strings) with names that begin
with `podcasts_player`. They follow the language of the page, not that of the
recording. `podcasts_player_hours`, `_minutes` and `_seconds` are read by screen
readers and have [plural forms](https://gohugo.io/functions/lang/translate/).
Add the forms that your language has, such as `one`, `few`, `many` and `other`.

## Scripts that use the player

The recording is the audio element of the page, with or without the player. Use its
standard properties, methods and events; the player follows every change.

```js
const page = document.querySelector("[data-podcast-episode-page]");
const audio = page.querySelector("section[data-podcast-audio] audio");
const player = audio.closest("podcast-player");

function seek(seconds) {
  if (player && player.seek) {
    return player.seek(seconds);
  }
  audio.currentTime = seconds;
  return true;
}

audio.addEventListener("timeupdate", () => console.log(audio.currentTime));
audio.addEventListener("durationchange", () => console.log(audio.duration));
```

| What | How |
|---|---|
| Identity | `data-podcast-episode-show` and `data-podcast-episode-page` of the page. Translations have the same values at other addresses. |
| Time | `audio.currentTime` with `timeupdate` and `seeking`. |
| Length | `audio.duration` with `durationchange`. It is `NaN` before anything is loaded. |
| State | `audio.paused`, `audio.ended` and `audio.error` with their events. |
| Change the position | `player.seek(seconds)` |

`seek()` takes fractions of a second. It never starts or pauses playback. Beyond a
known end it goes to the end. It returns `false`, and leaves the position, if the
value is not a number or if the recording cannot be moved there.

Before the browser knows what can be reached, for example before anything is
loaded, `true` means that the position is accepted. The player keeps the latest one
and applies it as soon as it can; a later choice of another script wins. No media
event reports such a position, which is why the player has a method for it. If it
turns out to be unreachable, the player shows a message, and playback starts at the
beginning and does not move there later. The end is not known before loading, so a
position beyond it is corrected only at the start of playback.

Do not move the audio element out of `<podcast-player>`. The element can be removed
and added again as a whole; its controls are then made anew. Class names and the
structure of the controls can change with any update.

## Test it in browsers

The browser test is optional. The build, `make check` and CI do not need it. It
uses [Playwright](https://playwright.dev/python/) in a container with Chromium and
Firefox. The image has the browsers but not the Python package, so install that
into a directory once. Both downloads need the network and about 4 GB:

```sh
make setup
mkdir /tmp/playwright
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v /tmp/playwright:/out \
  mcr.microsoft.com/playwright/python:v1.66.1-noble \
  pip install --target /out 'playwright==1.66.*'
PODCASTS_BROWSER_PYLIB=/tmp/playwright make test-browser
```

The test builds copies of the example sites with a silent recording of four hours,
serves them inside the container and has no network there. It reports each check as
`real`, with an actual playback, or `simulated`, where the script sets the
properties of the audio element.

| Variable | Meaning |
|---|---|
| `PODCASTS_BROWSER_PYLIB` | Directory with the Python package. |
| `PODCASTS_BROWSER_SHOTS` | Directory for screenshots of both views. |
| `PODCASTS_BROWSER_PYTHON` | A Python with Playwright and its browsers, to use in place of Docker. |

The container has no sound device. Firefox needs one for playback, so there the test
captures the sound of the element instead.

## Limitations

- Playback stops when the listener opens another page, as with the browser's
  control. The position is not saved, and there are no links to a time.
- There are no chapter marks and no transcript in the player.
- Speeds other than those of the list can only be set by a script.
- In a stream without a length, Chromium allows only a few seconds forward.
- Some browsers estimate the length of an MP3 file with a variable bit rate and no
  length in its header, so it can change during playback.
- The player has been tested in Chromium and Firefox on Linux. It has not been
  tested in Safari, on a phone or by hand with a screen reader.
