"""Browser smoke test of the episode player; TestBrowser runs this script.

It serves the two built example sites itself, with byte ranges and switchable
faults. A check is "real" when the browser itself plays, lays out or fails, and
"simulated" when media properties or functions are overridden. In Firefox the
audio goes into a captured stream, because a container has no audio device;
decoding, time and events stay the browser's own.
"""

import argparse
import contextlib
import functools
import mimetypes
import os
import re
import sys
import threading
import time
import traceback
from urllib.parse import quote
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from playwright.sync_api import sync_playwright

ORIGIN = "http://localhost:8907"
LONG = "/radio/@example-show/episodes/long/"
RUSSIAN = "/radio/ru/@example-show/episodes/long/"
PILOT = "/show/show/pilot/"
REMOTE = {  # episodes with audio on another host
    "S3": ("/radio/@example-show/episodes/outtakes/", "https://media.example.org/"),
    "a legacy address": ("/radio/@example-show/episodes/getting-started/", "https://site.example.org/"),
}
# Nothing but this server is reachable, also outside a container.
PROXY = {"server": "http://127.0.0.1:9", "bypass": "localhost"}
PLAY, SEEK, FULL, RATE, VOLUME = (f"[data-podcast-player={n}]" for n in ("play", "seek", "full", "rate", "volume"))
STATUS = "podcast-player [data-podcast-player=status]"
PANEL = "podcast-player .podcast-player"
COMPACT = "!!document.querySelector('podcast-player[data-podcast-compact]')"

# Runs before the scripts of every page.
INIT = """window.__csp = [];
addEventListener('securitypolicyviolation', e => __csp.push(e.violatedDirective + ' ' + e.blockedURI));
window.__seeks = [];  // positions of seek() calls; the event does not bubble, so capture
addEventListener('podcast-seek', e => __seeks.push(e.detail.position), true);"""
CAPTURE = """addEventListener('play', e => { const a = e.target;
  if (a.mozCaptureStream && !a.__captured) a.__captured = a.mozCaptureStream(); }, true);"""

results = {"ok": 0, "FAIL": 0}
pages = []  # of the running scenario; a failed check describes the last one


def check(name, condition, kind="real"):
    state, detail = "ok" if condition else "FAIL", ""
    open_pages = [page for page in pages if not page.is_closed()]
    if not condition and open_pages:
        detail = ": " + str(evaluate(open_pages[-1], """[audio && audio.paused, audio && audio.currentTime, audio && audio.playbackRate,
            scrollY, document.activeElement.outerHTML.slice(0, 60), player && player.textContent.replace(/\\s+/g, ' ').slice(-90)]"""))
    results[state] += 1
    print(f"{state} [{kind}] {name}{detail}", flush=True)


# --- Server ---------------------------------------------------------------

class Server(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, roots):
        super().__init__(("127.0.0.1", 8907), Handler)
        self.roots, self.faults = roots, []
        self.reset()

    def reset(self):
        for fault in self.faults:
            fault["release"].set()
        self.faults, self.log, self.css = [], [], ""
        self.cache = False  # whether pages may be kept, as by an ordinary host

    def fault(self, part, mode, value=None, suffix=""):
        """Misbehave for paths that contain part. Modes: noranges, 404, stall
        (until released), trickle (bytes per second), delay (seconds), cut
        (nothing from this byte on), stream (no length and no ranges), rewrite
        (function of a page)."""
        self.faults.append({"part": part, "suffix": suffix, "mode": mode, "value": value, "release": threading.Event()})
        return self.faults[-1]

    def media(self):
        return [path for path in self.log if path.endswith(".mp3")]

    def handle_error(self, request, client_address):
        pass  # browsers drop media connections all the time


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_GET(self):
        server, path = self.server, self.path.split("?")[0]
        server.log.append(path)
        faults = {f["mode"]: f for f in server.faults if f["part"] in path and path.endswith(f["suffix"])}
        if "delay" in faults:
            time.sleep(faults["delay"]["value"])
        if "stall" in faults:
            faults["stall"]["release"].wait(120)
        prefix, _, rest = path[1:].partition("/")
        root = server.roots.get(prefix, "/nowhere")
        name = os.path.normpath(os.path.join(root, rest))
        name = os.path.join(name, "index.html") if os.path.isdir(name) else name
        if path == "/__test.css":
            return self.reply(200, "text/css", server.css.encode())
        if "404" in faults or not name.startswith(root) or not os.path.isfile(name):
            return self.reply(404, "text/plain", b"not found")
        kind = mimetypes.guess_type(name)[0] or "application/octet-stream"
        if kind == "text/html":
            with open(name, "rb") as f:
                body = f.read()
            if "rewrite" in faults:
                body = faults["rewrite"]["value"](body)
            if server.css:  # the policy of the pages forbids inline styles
                body = body.replace(b"</head>", b'<link rel="stylesheet" href="/__test.css"></head>')
            caching = {"Cache-Control": "max-age=600"} if server.cache else {}
            return self.reply(200, "text/html; charset=utf-8", body, caching)

        size = os.path.getsize(name)
        start, end = 0, size - 1
        stream = "stream" in faults
        ranged = None if stream or "noranges" in faults else re.fullmatch(r"bytes=(\d+)-(\d*)", self.headers.get("Range") or "")
        if ranged:
            start, end = int(ranged[1]), min(int(ranged[2] or end), end)
        limit = faults["cut"]["value"] if "cut" in faults else size
        if start >= limit:
            self.close_connection = True
            return
        headers = {} if stream or "noranges" in faults else {"Accept-Ranges": "bytes"}
        if ranged:
            headers["Content-Range"] = f"bytes {start}-{end}/{size}"
        self.head(206 if ranged else 200, kind, None if stream else end - start + 1, headers)
        rate = faults.get("trickle", {}).get("value")
        with open(name, "rb") as f:
            f.seek(start)
            left = min(end + 1, limit) - start
            while left > 0:
                if rate:
                    time.sleep(0.1)
                block = f.read(min(left, rate // 10 if rate and server.faults else 1 << 16))
                self.wfile.write(b"%x\r\n%s\r\n" % (len(block), block) if stream else block)
                left -= len(block)
        if stream:
            self.wfile.write(b"0\r\n\r\n")
        self.close_connection = self.close_connection or limit <= end

    def head(self, status, kind, length, headers={}):
        self.send_response(status)
        size = {"Transfer-Encoding": "chunked"} if length is None else {"Content-Length": str(length)}
        for key, value in {"Content-Type": kind, **size, "Cache-Control": "no-store", **headers}.items():
            self.send_header(key, value)
        self.end_headers()

    def reply(self, status, kind, body, headers={}):
        self.head(status, kind, len(body), headers)
        self.wfile.write(body)


# --- Pages ----------------------------------------------------------------

class Env:
    def __init__(self, playwright, browser, engine, server, shots):
        self.playwright, self.browser, self.engine, self.server, self.shots = playwright, browser, engine, server, shots
        self.contexts, self.external, self.errors, self.expect_errors = [], [], [], False
        self.violations = []  # of documents that are gone
        self.stand_ins = []  # foreign addresses that a scenario answers itself

    def open(self, path, width=1280, height=800, wait=True, goto="load", clock=False, init="", browser=None, **options):
        """A page in a context of its own. init runs before the scripts of each of its documents."""
        context = (browser or self.browser).new_context(viewport={"width": width, "height": height}, **options)
        context.set_default_timeout(15000)
        self.contexts.append(context)
        context.add_init_script(INIT + (CAPTURE if self.engine == "firefox" else "") + init)
        context.on("request", lambda r: r.url.startswith((ORIGIN, "data:", *self.stand_ins)) or self.external.append(r.url))
        page = self.tab(context)
        if clock:
            page.clock.install()
        self.visit(page, path, wait, goto)
        return page

    def tab(self, context):
        """Another page of a context: it shares local storage, not session storage."""
        page = context.new_page()
        pages.append(page)
        page.on("pageerror", lambda e: self.errors.append(str(e)))
        return page

    def visit(self, page, path, wait=True, goto="load"):
        """Open another address in the same page."""
        self.collect(page)
        page.goto(ORIGIN + path, wait_until=goto)
        if wait:
            page.wait_for_selector(PANEL, state="attached")

    def reload(self, page, wait=True, goto="load"):
        self.collect(page)
        page.reload(wait_until=goto)
        if wait:
            page.wait_for_selector(PANEL, state="attached")

    def collect(self, page):
        """Keep the policy violations of a document before it goes away."""
        if not page.is_closed() and page.url.startswith(ORIGIN):
            self.violations += evaluate(page, "window.__csp || []")

    @contextlib.contextmanager
    def launch(self, **options):
        """A browser with other settings, for the pages that a scenario opens in it."""
        browser = getattr(self.playwright, self.engine).launch(proxy=PROXY, **options)
        try:
            yield browser
            self.close()
        finally:
            browser.close()

    def close(self):
        """End a scenario; what no page may ever do is checked here."""
        for page in pages:
            self.collect(page)
        csp = self.violations
        pages.clear()
        for context in self.contexts:
            context.close()
        if csp or self.external or (self.errors and not self.expect_errors):
            check(f"no policy violation, foreign request or script error: {csp} {self.external} {self.errors}", False)
        self.contexts, self.external, self.errors, self.expect_errors = [], [], [], False
        self.violations, self.stand_ins = [], []
        self.server.reset()


def evaluate(page, expression, arg=None):
    """Evaluate with "audio" and "player" in scope."""
    return page.evaluate("arg => { const audio = document.querySelector('audio'), player = document.querySelector('podcast-player');"
                         f" return ({expression}); }}", arg)


def run(page, statements):
    evaluate(page, f"(() => {{ {statements} }})()")


def until(page, expression, timeout=10):
    """Poll, because wait_for_function needs eval, which the policy forbids."""
    end = time.monotonic() + timeout
    while not evaluate(page, expression):
        if time.monotonic() > end:
            return False
        page.wait_for_timeout(50)
    return True


def shows(page, selector, wanted, timeout=5):
    return until(page, f"document.querySelector({selector!r}).textContent.trim() === {wanted!r}", timeout)


def near(page, seconds, above=0.3, timeout=3):
    """The position, or up to some seconds after it."""
    return until(page, f"audio.currentTime > {seconds} - 0.3 && audio.currentTime < {seconds} + {above}", timeout)


def strings(page):
    """The texts that the page gives to the script, in its language."""
    return evaluate(page, "JSON.parse(document.querySelector('template[data-podcast-strings]').dataset.podcastStrings)")


def position(page):
    return evaluate(page, "audio.currentTime")


def seek(page, seconds):
    return evaluate(page, "player.seek(arg)", seconds)


def play(page, past=0.2):
    page.locator(PLAY).click()
    return until(page, f"!audio.paused && audio.currentTime > {past}", 15)


def focused(page, selector):
    return evaluate(page, f"document.activeElement === document.querySelector({selector!r})")


def box(page, selector):
    return evaluate(page, f"document.querySelector({selector!r}).getBoundingClientRect().toJSON()")


def scroll(page, to="document.documentElement.scrollHeight"):
    run(page, f"scrollTo(0, {to})")


def compact(page, wanted=True):
    return until(page, COMPACT if wanted else "!" + COMPACT, 5)


def reach_end(page):
    """Scroll to the end, and again once the bar has added room there."""
    for _ in range(2):
        scroll(page)
        compact(page)
        page.wait_for_timeout(200)


# --- Fallback and lifecycle -----------------------------------------------

def native(page, what):
    state = evaluate(page, """[document.querySelectorAll('audio').length, audio.controls,
        document.querySelectorAll('.podcast-player').length, audio.getBoundingClientRect().height > 0, audio.src,
        document.querySelector('[data-podcast-audio] a[href$=".mp3"]')?.href]""")
    served = page.request.get(state[5], headers={"Range": "bytes=0-2"}).body()
    check(f"{what}: the native control and the direct link to the file",
          state[:4] == [1, True, 0, True] and state[5] == state[4] and served == b"ID3")


def fallback(env):
    server = env.server
    native(env.open(LONG, java_script_enabled=False, wait=False), "without JavaScript")
    env.close()
    page = env.open(PILOT, java_script_enabled=False, wait=False)
    native(page, "short recording without JavaScript")
    if env.engine == "chromium":  # Firefox needs a script here, see CAPTURE
        page.locator("audio").focus()
        page.keyboard.press("Space")
        check("without JavaScript the native control plays to the end", until(page, "audio.ended"))
    env.close()

    def rewrite(old, new):
        return lambda: server.fault(LONG, "rewrite", lambda body: re.sub(old, new, body))

    for what, break_it in (
        ("player.js blocked", lambda: server.fault("/podcasts/player.", "404", suffix=".js")),
        ("player.css missing", lambda: server.fault("/podcasts/player.", "404", suffix=".css")),
        ("broken strings", rewrite(rb'data-podcast-strings="\{', b'data-podcast-strings="x{')),
        ("theme without the head partial", rewrite(rb"<(link|script)[^>]*/podcasts/[^>]*>(</script>)?", b"")),
    ):
        break_it()
        env.expect_errors = True
        page = env.open(LONG, wait=False)
        page.wait_for_timeout(300)
        native(page, what)
        env.close()

    server.css = ":root { --podcast-player: none }"
    page = env.open(LONG, wait=False)
    page.wait_for_timeout(300)
    native(page, "a theme that wants the native control")
    check("seek() works with the native control too", seek(page, 1234.5) and near(page, 1234.5, 0.01))
    env.close()

    server.fault("/podcasts/player.", "delay", 2, suffix=".css")
    page = env.open(LONG)
    check("a late style sheet only delays the player", evaluate(page, "!audio.controls && document.querySelectorAll('.podcast-player').length === 1"))
    env.close()

    server.fault("/podcasts/player.", "delay", 3, suffix=".js")
    page = env.open(LONG, wait=False, goto="commit")
    page.wait_for_selector("audio")
    run(page, "window.__audio = audio; audio.focus()")
    page.keyboard.press("Space")
    check("late script: the native control plays before it",
          until(page, "!audio.paused && audio.currentTime > 0.3", 2) and not page.query_selector(PANEL))
    run(page, "window.__pauses = 0; audio.addEventListener('pause', () => __pauses++)")
    page.wait_for_selector(PANEL, state="attached")
    check("late script: playback goes on in the same element, and focus moves to Play",
          until(page, f"audio.currentTime > {position(page) + 0.3}") and evaluate(page, "audio === __audio && __pauses === 0")
          and focused(page, PLAY) and shows(page, PLAY + " span", strings(page)["pause"]))


def one_of_each(page, what):
    """One panel, one listener for each control, no native controls."""
    single = evaluate(page, "document.querySelectorAll('audio, .podcast-player').length === 2 && !audio.controls")
    run(page, "audio.pause(); audio.currentTime = 100")
    page.wait_for_timeout(100)
    page.locator("[data-podcast-skip='30']").click()
    skipped = near(page, 130)
    run(page, "window.__events = []; audio.onplay = () => __events.push('play'); audio.onpause = () => __events.push('pause')")
    page.locator(PLAY).click()
    page.wait_for_timeout(500)
    check(f"{what}: one panel, a skip moves once, a click toggles once",
          single and skipped and evaluate(page, "__events") == ["play"])
    run(page, "audio.pause()")


def lifecycle(env):
    page = env.open(LONG)
    page.add_script_tag(url=evaluate(page, "document.querySelector('script[src*=\"/player.\"]').src"))
    one_of_each(page, "script run again")
    play(page, position(page) + 0.3)
    run(page, "const next = player.nextSibling, parent = player.parentNode; player.remove(); parent.insertBefore(player, next)")
    check("removed and appended while playing: playback goes on", until(page, f"audio.currentTime > {position(page) + 0.5}"))
    one_of_each(page, "removed and appended")
    run(page, "player.replaceWith(player.cloneNode(true))")
    one_of_each(page, "replaced by a clone")
    run(page, "window.__player = player; player.remove()")
    check("removal restores the native control", page.evaluate("__player.querySelector('audio').controls"))


def enhancement(env):
    fallback(env)
    env.close()
    lifecycle(env)


# --- Playback -------------------------------------------------------------

def short(env):
    page = env.open(PILOT)
    texts = strings(page)
    check("short recording: plays to the end and offers to play again",
          play(page, 0.1) and until(page, "audio.ended") and shows(page, PLAY + " span", texts["replay"]))
    page.locator(PLAY).click()
    check("play again starts from the beginning", until(page, "!audio.paused && audio.currentTime < 0.6", 3))


def long_recording(env):
    page = env.open(LONG)
    elapsed, total = "[data-podcast-player=elapsed]", "[data-podcast-player=total]"
    page.wait_for_timeout(1000)
    check("before play: nothing requested, the stated duration is shown", not env.server.media() and shows(page, total, "4:00:00"))
    accepted = [seek(page, 300), seek(page, 600)]
    check("a seek before play is shown and requests nothing", shows(page, elapsed, "0:10:00") and not env.server.media())
    check("of two seeks before play, the later one is kept", accepted == [True, True] and position(page) == 600)
    check("play starts there, and the real duration replaces the stated one",
          play(page, 600.2) and position(page) < 610 and shows(page, total, "4:01:40"))

    page.locator(PLAY).click()
    duration = evaluate(page, "audio.duration")
    for start, skip, wanted in ((100, "30", 130), (5, "-15", 0), (duration - 10, "30", "audio.duration")):
        seek(page, start)
        page.locator(f"[data-podcast-skip='{skip}']").click()
        # The end is read anew: Firefox corrects its estimate and may end a little after it.
        check(f"skip {skip} from {start:.0f}, clamped to the recording", near(page, wanted, 2) and evaluate(page, "audio.paused"))
    seek(page, 1234.567)
    check("a fractional position is exact and stays paused", near(page, 1234.567, 0.01) and evaluate(page, "audio.paused"))
    seek(page, 3598.5)
    page.locator(PLAY).click()
    check("playback passes the first hour", until(page, "audio.currentTime > 3600.1") and shows(page, elapsed, "1:00:00"))
    page.locator(PLAY).click()
    seek(page, 100)
    page.locator(SEEK).focus()
    for key, wanted in (("ArrowRight", 105), ("Shift+ArrowLeft", 104), ("PageUp", 164), ("PageDown", 104), ("Home", 0),
                        ("End", "audio.duration")):
        page.keyboard.press(key)
        check(f"key {key} on the position", near(page, wanted, 2 if key == "End" else 0.3))
    replay = shows(page, PLAY + " span", strings(page)["replay"])
    page.locator(PLAY).click()
    check("paused at the end, one press of Play again plays from the start",
          replay and until(page, "!audio.paused && audio.currentTime > 0.2 && audio.currentTime < 5", 5))

    r = box(page, SEEK)
    y = r["y"] + r["height"] / 2

    def drag():
        run(page, "audio.currentTime = 1450")  # the handle is at a tenth
        until(page, "!audio.seeking")
        page.mouse.move(r["x"] + r["width"] * 0.1, y)
        page.mouse.down()
        page.mouse.move(r["x"] + r["width"] * 0.5, y, steps=5)

    def undisturbed():
        return 1450 <= position(page) < 1470 and not evaluate(page, "audio.paused")

    drag()
    page.wait_for_timeout(700)
    check("a drag previews while playback goes on", undisturbed() and page.locator(elapsed).text_content() > "1:50")
    page.mouse.up()
    check("release takes the position", until(page, "Math.abs(audio.currentTime / audio.duration - 0.5) < 0.05", 3))
    drag()
    page.keyboard.press("Escape")
    page.mouse.up()
    page.wait_for_timeout(500)
    check("Escape during a drag leaves playback alone", undisturbed())


def touch(env):
    page = env.open(LONG, width=375, height=700, has_touch=True, reduced_motion="reduce")
    page.locator(PLAY).tap()
    started = until(page, "!audio.paused && audio.currentTime > 0.2")
    page.locator(SEEK).tap()  # in the middle
    check("tapping plays and chooses a position", started and until(page, "Math.abs(audio.currentTime / audio.duration - 0.5) < 0.05", 3))
    reach_end(page)
    page.locator(FULL).tap()
    check("tapping the button of the compact view returns to the player at once", compact(page, False) and evaluate(page, "!audio.paused"))


def remote_host(env):
    for what, (path, host) in REMOTE.items():
        env.stand_ins.append(host)
        page = env.open(path)
        asked = []

        def answer(route):  # without any CORS header
            asked.append(route.request.url)
            route.fulfill(path=os.path.join(env.server.roots["show"], "audio/pilot.mp3"), content_type="audio/mpeg")

        page.route(host + "**", answer)
        link = page.locator("section[data-podcast-audio] a").get_attribute("href")
        page.wait_for_timeout(300)
        quiet_before = not asked
        check(f"a recording with {what} plays from the address of its link",
              quiet_before and play(page) and set(asked) == {link} and link.startswith(host))
        env.close()


def one_recording(env):
    page = env.open(LONG, width=800, height=600)
    run(page, "window.__audio = audio; window.__lost = [];"
              " ['emptied', 'error'].forEach(t => audio.addEventListener(t, () => __lost.push(t)))")
    page.locator(RATE).select_option(value="1.25")
    page.locator(VOLUME).fill("40")
    play(page, 1)
    scroll(page)
    in_bar = compact(page)
    page.locator(PLAY).click()
    paused = position(page)
    page.wait_for_timeout(300)
    page.locator(PLAY).click()
    check("one recording: compact after scrolling, paused and resumed there",
          in_bar and until(page, f"audio.currentTime > {paused + 0.3}") and position(page) < paused + 3)
    page.locator(FULL).click()
    full = compact(page, False)
    r = box(page, PANEL)
    check("Show full player: the full view in the window, focus on Play",
          full and r["top"] >= 0 and r["bottom"] <= 600 and focused(page, PLAY))
    state = evaluate(page, "[audio === __audio, audio.paused, audio.playbackRate, audio.volume, __lost.length]")
    check("one recording: same element, speed and volume, never reloaded", state == [True, False, 1.25, 0.4, 0])


def no_compact_view(env):
    env.server.css = ":root { --podcast-player: full }"
    page = env.open(LONG)
    play(page)
    scroll(page)
    page.wait_for_timeout(500)
    check("a theme can switch the compact view off", not evaluate(page, COMPACT) and evaluate(page, "!audio.paused"))


def playback(env):
    for scenario in (short, long_recording, touch, remote_host, one_recording, no_compact_view):
        scenario(env)
        env.close()


# --- Compact view ---------------------------------------------------------

def above_bar(page):
    """Whether the end of the page is above the bar."""
    bottom = evaluate(page, "Math.max(...[...document.querySelectorAll('main :is(a, p, li, dt, dd, pre, table, h2, summary)')]"
                            ".filter(e => !e.closest('.podcast-player') && e.checkVisibility())"
                            ".map(e => e.getBoundingClientRect().bottom))")
    return bottom <= box(page, PANEL)["top"] + 1


def start_compact(env, css="", width=800, height=600):
    env.server.css = css
    page = env.open(LONG, width=width, height=height)
    play(page)
    reach_end(page)
    return page


def compact_view(env):
    page = env.open(LONG, width=800, height=600)
    play(page)
    reach_end(page)
    check("compact view at the bottom when the player is above the window, the end of the page above it",
          compact(page) and abs(box(page, PANEL)["bottom"] - 600) < 1 and above_bar(page))
    scroll(page, 0)
    page.set_viewport_size({"width": 800, "height": 300})
    check("compact view when the player is below the window", compact(page) and box(page, "podcast-player")["top"] >= 300)
    page.set_viewport_size({"width": 800, "height": 600})

    page.locator(SEEK).focus()
    covered = []
    for _ in range(45):
        page.keyboard.press("Tab")
        page.wait_for_timeout(100)  # until the bar has followed the scroll
        # A box taller than the space above the bar cannot be fully visible.
        covered += evaluate(page, """(() => { const e = document.activeElement, r = e.getBoundingClientRect();
            const bar = document.querySelector('.podcast-player').getBoundingClientRect();
            const bad = e !== document.body && !e.closest('podcast-player') && player.hasAttribute('data-podcast-compact')
                && r.bottom > bar.top + 1 && r.top < bar.bottom && (r.height < bar.top || r.top >= bar.top - 1);
            return bad ? [e.textContent.trim().slice(0, 30)] : []; })()""")
    check(f"Tab never leaves focus covered by the bar {covered[:4]}", not covered)

    # One jump from the full view: the bar appears after the browser has scrolled.
    scroll(page, 0)
    compact(page, False)
    page.locator(PLAY).focus()
    run(page, "document.querySelector('main summary').focus()")
    compact(page)
    page.wait_for_timeout(300)
    check("focus that jumps to the end is not left under the bar",
          box(page, "main summary")["bottom"] <= box(page, PANEL)["top"] + 1)

    scroll(page, 0)
    compact(page, False)
    page.locator(PLAY).focus()
    for _ in range(4):
        page.keyboard.press("PageDown")
        page.wait_for_timeout(150)
    kept = compact(page) and focused(page, PLAY)
    page.keyboard.press("Space")
    check("focus stays on Play through PageDown, and Space pauses", kept and until(page, "audio.paused", 3) and focused(page, PLAY))
    env.close()

    page = start_compact(env, width=320, height=256)
    check("320x256: one row, less than a quarter of the height", box(page, PANEL)["height"] < 64 and above_bar(page))
    env.close()
    page = start_compact(env, "body::after { content: ''; position: fixed; inset: auto 0 0; block-size: 60px }"
                              ".podcast { --podcast-player-offset: 60px }")
    check("offset on .podcast: the bar is above a bar of the theme, the end of the page above both",
          abs(box(page, PANEL)["bottom"] - 540) < 1 and above_bar(page))
    env.close()

    env.server.css = "main { transform: translateZ(0) }"
    page = env.open(LONG, width=800, height=600)
    play(page)
    misplaced = []
    height = evaluate(page, "document.documentElement.scrollHeight")
    for y in (700, height // 2, height - 900, height - 600):
        scroll(page, y)
        page.wait_for_timeout(250)
        misplaced += [y] if evaluate(page, COMPACT) and abs(box(page, PANEL)["bottom"] - 600) > 1 else []
    check(f"inside a transformed element there is no misplaced bar {misplaced}", not misplaced)
    # One jump to where the end of that element is in the window.
    scroll(page, 0)
    compact(page, False)
    page.wait_for_timeout(250)
    scroll(page)
    page.wait_for_timeout(250)
    check("nor after a jump to its end", not evaluate(page, COMPACT) or abs(box(page, PANEL)["bottom"] - 600) <= 1)


# --- Failures and simulated states ----------------------------------------

def resumes(page, seconds):
    """Whether it plays again from there, at the speed chosen before."""
    return (until(page, f"!audio.paused && audio.currentTime > {seconds + 0.2} && audio.currentTime < {seconds + 15}", 15)
            and evaluate(page, "audio.playbackRate") == 1.5)


def refused_and_missing(env):
    server = env.server
    page = env.open(LONG)
    texts = strings(page)
    run(page, """const original = audio.play.bind(audio);
        audio.play = () => { audio.play = original; return Promise.reject(new DOMException('no', 'NotAllowedError')); }""")
    page.locator(PLAY).click()
    check("refused play(): a message, the button says Play",
          shows(page, STATUS, texts["blocked"]) and shows(page, PLAY + " span", texts["play"]), "simulated")
    check("refused play(): the next press works", play(page) and shows(page, STATUS, ""), "simulated")
    env.close()

    server.fault(".mp3", "404")
    page = env.open(LONG)
    page.locator(RATE).select_option(value="1.5")
    seek(page, 600)
    page.locator(PLAY).click()
    offered = shows(page, PLAY + " span", texts["retry"], 10) and shows(page, STATUS, texts["failed"])
    count = len(server.media())
    page.wait_for_timeout(2000)
    check("missing file: Try again, a message, the link, and no automatic retry",
          offered and len(server.media()) == count and page.locator("[data-podcast-audio] a[href$='.mp3']").is_visible())
    server.faults.clear()
    page.locator(PLAY).click()
    check("repaired: Try again plays at the same position and speed", resumes(page, 600))
    env.close()

    server.fault(".mp3", "404")
    page = env.open(LONG)
    seek(page, 900)
    page.locator(PLAY).click()
    shows(page, PLAY + " span", texts["retry"], 10)
    server.faults.clear()
    run(page, "audio.load(); audio.currentTime = 50; audio.play()")
    check("after a failure, another script loads again and chooses the position",
          until(page, "!audio.paused && audio.currentTime > 50.2", 15) and position(page) < 65)


def connection_cut(env):
    env.server.fault(".mp3", "cut", 2_000_000)  # the first 500 seconds
    # Slow, so that the cut is not reached before the seek: a browser may then
    # take what has arrived for all that can be chosen.
    env.server.fault(".mp3", "trickle", 40_000)
    page = env.open(LONG)
    texts = strings(page)
    page.locator(RATE).select_option(value="1.5")
    play(page)
    seek(page, 3000)
    # Either the browser reports a failure, or it keeps waiting and retries by
    # itself; then the player offers to load again after a while.
    if shows(page, PLAY + " span", texts["retry"]):
        check("connection cut: a message", shows(page, STATUS, texts["network"]))
        page.wait_for_timeout(2000)
        presses = 1
    else:
        check("connection cut: a message that it takes long", shows(page, STATUS, texts["slow"], 20))
        presses = 2  # pause, then play
    env.server.faults.clear()
    for _ in range(presses):
        page.locator(PLAY).click()
    check("connection cut, repaired: playback resumes at the same position and speed", resumes(page, 3000))


def waiting(env):
    server = env.server
    server.fault(".mp3", "trickle", 2000)
    page = env.open(LONG)
    texts = strings(page)
    page.locator(PLAY).click()
    check("data that trickles in: Loading soon after the press", shows(page, STATUS, texts["loading"], 2.5) and server.media())
    env.close()

    stall = server.fault(".mp3", "stall")
    page = env.open(LONG, clock=True)
    page.locator(PLAY).click()
    page.clock.run_for(500)
    early = page.locator(STATUS).text_content()
    page.clock.run_for(1000)
    check("stall: Loading after a second, not at once", early == "" and shows(page, STATUS, texts["loading"]))
    page.clock.run_for(15000)
    check("stall: a message that it takes long", shows(page, STATUS, texts["slow"]))
    page.locator(PLAY).click()
    run(page, "window.__loads = 0; audio.addEventListener('loadstart', () => __loads++)")
    stall["release"].set()
    server.faults.remove(stall)
    gone = shows(page, STATUS, "", 15)
    page.locator(PLAY).click()
    check("paused, then data: the message goes, and Play goes on without loading again",
          gone and until(page, "!audio.paused && audio.currentTime > 0.3", 15) and evaluate(page, "__loads") == 0)
    env.close()

    server.fault(".mp3", "noranges")
    server.fault(".mp3", "trickle", 40_000)  # so that not all of it is there
    page = env.open(LONG)
    play(page, 1)
    before = position(page)
    moved = seek(page, 14000)
    page.wait_for_timeout(500)
    check("no byte ranges: a position is refused with a message, without a jump",
          not moved and before <= position(page) < before + 5 and shows(page, STATUS, strings(page)["unseekable"]))


def during_early_seek(env, early, action):
    """Request an early position, play, and act on the first "seeking" event. The
    action sets window.__ran to true if the scenario happened."""
    # Firefox sometimes discards the position and sends no such event, or has data
    # by then, so that a request is refused at once.
    for attempt in range(5):
        env.server.fault(".mp3", "noranges")
        # Chromium needs more data before it has metadata.
        env.server.fault(".mp3", "trickle", 40_000 if env.engine == "firefox" else 400_000)
        page = env.open(LONG)
        seek(page, early)
        run(page, f"audio.addEventListener('seeking', () => {{ if (audio.readyState < 3) {{ {action} }} }}, {{once: true}})")
        page.locator(PLAY).click()
        if until(page, "window.__ran === true", 5) or attempt == 4:
            return page
        env.close()


def early_choices(env):
    server = env.server
    from_start = "!audio.paused && audio.readyState > 2 && audio.currentTime > 0.5 && audio.currentTime < 5"
    server.fault(".mp3", "noranges")
    server.fault(".mp3", "trickle", 40_000)
    page = env.open(LONG)
    accepted = seek(page, 14000)
    page.locator(PLAY).click()
    said = shows(page, STATUS, strings(page)["unseekable"], 15)
    playing = until(page, "!audio.paused && audio.currentTime > 0.5", 15)
    # Firefox moves by itself to the end of what has arrived; the player goes back.
    check("no byte ranges: an early position that cannot be reached is reported, and playback starts at the beginning",
          accepted and said and playing and position(page) < 3)
    env.close()

    # Another script acts while the browser goes to the early position.
    page = during_early_seek(env, 12, "audio.currentTime = 0.5; window.__ran = true;")
    on = until(page, "audio.currentTime > 1", 15)
    there = until(page, "audio.buffered.length && audio.buffered.end(audio.buffered.length - 1) > 15", 20)
    page.wait_for_timeout(500)
    check("no byte ranges: another script's choice during the early seek stays",
          evaluate(page, "window.__ran === true") and on and there and position(page) < 11)
    env.close()

    # It writes and then asks the player, before the event of its write.
    page = during_early_seek(env, 600, "setTimeout(() => { audio.currentTime = 1; window.__ran = player.seek(12); });")
    ran = until(page, "window.__ran === true", 5)
    refused = f"player.textContent.includes({strings(page)['unseekable']!r})"
    if env.engine == "firefox":
        # Playing on from 1 would come to 12 too, but over 6. Or Firefox can play
        # from 1 before 12 is loaded, and then the request is refused, not lost.
        counted = until(page, """audio.currentTime >= 12 && audio.currentTime < 14 &&
            !Array.from({length: audio.played.length}, (_, i) => i)
                .some(i => audio.played.start(i) <= 6 && audio.played.end(i) >= 6) || """ + refused, 20)
    else:  # without byte ranges Chromium cannot seek at all
        counted = until(page, refused, 20) and position(page) < 11
    check("no byte ranges: a request right after another script's write is the one that counts", ran and counted)
    env.close()

    # Chromium itself sometimes never ends a seek that replaces another one right
    # after the metadata, also without the player. Only then start over.
    for attempt in range(4):
        server.fault(".mp3", "stream")
        server.fault(".mp3", "trickle", 40_000 if env.engine == "firefox" else 300_000)
        page = env.open(LONG)
        seek(page, 1240)
        page.locator(PLAY).click()
        started = until(page, from_start, 8)
        if started or attempt == 3 or not evaluate(page, "audio.seeking && audio.readyState === 1 && audio.currentTime === 0"):
            break
        env.close()
    check("a stream without a length: an early position is reported, and playback starts at the beginning",
          started and shows(page, STATUS, strings(page)["unseekable"]))
    page.locator(PLAY).click()
    page.locator(PLAY).click()  # the next start takes the message away
    until(page, "!audio.paused && audio.readyState > 2")
    before = position(page)
    moved = seek(page, 12000)
    check("a stream without a length: a position that is not loaded is refused while it plays",
          not moved and shows(page, STATUS, strings(page)["unseekable"]) and until(page, f"audio.currentTime > {before + 0.5}")
          and position(page) < before + 5)
    env.close()

    server.fault(".mp3", "noranges")
    server.fault(".mp3", "trickle", 40_000)
    page = env.open(LONG)
    seek(page, 14000)
    run(page, "const next = player.nextSibling, parent = player.parentNode; player.remove(); parent.insertBefore(player, next)")
    check("removed and added again, an early position is still reported",
          (page.locator(PLAY).click(), until(page, from_start, 15))[1] and shows(page, STATUS, strings(page)["unseekable"]))
    env.close()

    page = env.open(LONG)
    seek(page, 600)
    run(page, "window.__place = [player.parentNode, player.nextSibling]; window.__player = player; window.__audio = audio;"
              " player.remove()")
    page.wait_for_timeout(100)  # the removal pauses it a little later
    page.evaluate("() => { __audio.play(); }")
    end = time.monotonic() + 15
    while not page.evaluate("__audio.currentTime > 602") and time.monotonic() < end:
        page.wait_for_timeout(50)
    run(page, "__place[0].insertBefore(__player, __place[1])")
    page.wait_for_timeout(300)
    check("added again after it has played elsewhere, it does not jump back", 602 < position(page) < 620)
    env.close()

    server.css = ":root { --podcast-player: none }"
    page = env.open(LONG, wait=False)
    seek(page, 600)
    run(page, "audio.currentTime = 0; audio.play()")
    check("with the native control, a later choice of the start is not overridden",
          until(page, "audio.currentTime > 0.5", 15) and position(page) < 5)
    env.close()

    page = env.open(LONG)
    seek(page, 14450)  # beyond the stated length, not beyond the real one
    enabled = page.locator(SEEK).get_attribute("aria-disabled") == "false"
    page.locator("[data-podcast-skip='30']").click()
    page.locator(SEEK).press("ArrowRight")
    check("from there, forward does not lead back", position(page) == 14450)
    page.locator(SEEK).press("Home")
    check("an early position beyond the stated length can be corrected on the timeline", enabled and position(page) == 0)
    env.close()

    page = env.open(LONG)
    seek(page, 600)
    run(page, "audio.currentTime = 50")
    check("a later choice of another script before loading is not overridden",
          play(page, 50.2) and position(page) < 65 and shows(page, "[data-podcast-player=elapsed]", "0:00:50"))
    env.close()


def durations(env):
    page = env.open(LONG)
    run(page, """window.__duration = NaN; window.__time = 0;
        Object.defineProperty(audio, 'duration', {get: () => __duration});
        Object.defineProperty(audio, 'currentTime', {get: () => __time, set: v => __time = v});""")
    for what, duration, at, wanted in (
        ("unknown: the stated one", "NaN", "0", "4:00:00"), ("infinite, negative time", "Infinity", "-5", "4:00:00"),
        ("corrected shorter", "100", "0", "1:40"), ("corrected longer", "20000", "NaN", "5:33:20"),
        ("stated one too short", "NaN", "15000", "–:––"), ("over 100 hours", "400000", "399999", "111:06:40"),
    ):
        run(page, f"__duration = {duration}; __time = {at}; audio.dispatchEvent(new Event('durationchange'))")
        shown = evaluate(page, f"""player.querySelector('.podcast-player').textContent
            + document.querySelector('{SEEK}').getAttribute('aria-valuetext')""")
        check(f"duration {what}: {wanted}", shows(page, "[data-podcast-player=total]", wanted)
              and not re.search(r"NaN|Infinity|undefined|(?<![\w–])-\d", shown), "simulated")


def quiet(env):
    page = env.open(LONG)
    play(page, 1)
    page.locator(SEEK).focus()
    page.wait_for_timeout(300)
    run(page, f"""window.__changes = 0;
        new MutationObserver(() => __changes++).observe(document.querySelector('{STATUS}'),
            {{childList: true, characterData: true, subtree: true}});
        new MutationObserver(() => __changes++).observe(document.querySelector('{SEEK}'),
            {{attributeFilter: ['aria-valuetext', 'aria-label']}});""")
    before = position(page)
    page.wait_for_timeout(3000)
    check("while playing, no change of the live region or of the focused slider's text",
          evaluate(page, "__changes") == 0 and position(page) > before + 2)


def interrupted(env):
    elapsed = "[data-podcast-player=elapsed]"
    page = env.open(LONG)
    empty = evaluate(page, f"getComputedStyle(document.querySelector('{STATUS}')).display")
    check("the empty live region is there before its first message", empty != "none")

    page.locator(VOLUME).fill("40")
    page.locator(VOLUME).fill("0")
    page.locator("[data-podcast-player=mute]").click()
    check("unmuting after the volume was moved to 0 returns to the one before", until(page, "!audio.muted && audio.volume === 0.4", 3))

    seek(page, 100)
    check("seek() refuses what is not a number, and takes one in a string",
          evaluate(page, "[null, '', ' ', true, [], 'x', undefined].every(v => player.seek(v) === false) && audio.currentTime === 100")
          and evaluate(page, "player.seek('100.5')") and near(page, 100.5) and seek(page, 100))
    page.locator(SEEK).focus()
    # A context menu takes the end of the press.
    run(page, f"document.querySelector('{SEEK}').dispatchEvent(new PointerEvent('pointerdown', {{pointerId: 1, button: 2, bubbles: true}}))")
    page.keyboard.press("ArrowRight")
    check("the keyboard works after a press of another mouse button", near(page, 105), "simulated")

    play(page, 105.3)
    run(page, f"""const slider = document.querySelector('{SEEK}'); slider.value = 5000; slider.dispatchEvent(new Event('input'));
        Object.defineProperty(audio, 'seekable', {{configurable: true, get: () => ({{length: 0}})}});
        slider.dispatchEvent(new Event('change')); delete audio.seekable;""")
    check("a choice that became impossible is dropped, and the time goes on",
          until(page, f"document.querySelector('{elapsed}').textContent.startsWith('0:01:')", 3), "simulated")
    env.close()

    env.server.fault(".mp3", "noranges")
    env.server.fault(".mp3", "trickle", 40_000)
    page = env.open(LONG)
    run(page, """const own = Object.getOwnPropertyDescriptor(HTMLMediaElement.prototype, 'currentTime');
        Object.defineProperty(audio, 'currentTime', {get() { return own.get.call(this); },
            set(v) { if (this.readyState > 0) own.set.call(this, v); }});""")
    seek(page, 14000)
    page.locator(PLAY).click()
    check("a start position that turns out to be impossible is dropped",
          until(page, f"audio.currentTime > 0.5 && document.querySelector('{elapsed}').textContent.startsWith('0:00:')", 15), "simulated")


def simulated_media(env, path=LONG, wait=True):
    """A page whose audio element reports what window.testMedia says."""
    page = env.open(path, wait=wait)
    run(page, """
        const m = window.testMedia = {
            time: 10, duration: 100, ready: 4, ranges: [[0, 100]],
            paused: true, seeking: false, starts: [], writes: [], ignoreEarly: false
        };
        Object.defineProperties(audio, {
            readyState: {get: () => m.ready},
            duration: {get: () => m.duration},
            paused: {get: () => m.paused},
            seeking: {get: () => m.seeking},
            ended: {get: () => false},
            seekable: {get() {
                const r = m.ranges;
                return {length: r.length, start: i => r[i][0], end: i => r[i][1]};
            }},
            buffered: {get() {
                const r = m.buffered || m.ranges;
                return {length: r.length, start: i => r[i][0], end: i => r[i][1]};
            }},
            currentTime: {
                get: () => m.time,
                set(t) {
                    m.writes.push(t);
                    if (!m.ready) {
                        if (!m.ignoreEarly) m.time = t;
                        return;
                    }
                    if (!m.ranges.length) return;
                    if (m.ranges.some(([lo, hi]) => lo <= t && t <= hi)) m.time = t;
                    else m.time = m.ranges.flat().sort((a, b) => Math.abs(a-t) - Math.abs(b-t))[0];
                }
            }
        });
        audio.play = () => { m.starts.push(m.time); return Promise.resolve(); };
        m.emit = (...events) => events.forEach(name => audio.dispatchEvent(new Event(name)));
        m.emit("durationchange", "timeupdate");
    """)
    return page


def seek_regressions(env):
    """Keep the actual component and DOM. Simulate the timing and ranges of the media."""
    media = functools.partial(simulated_media, env)

    page = media()
    run(page, 'testMedia.ranges = [[0, 20], [80, 100]]; testMedia.emit("progress")')
    result = seek(page, 60)
    check("seek into a gap fails without moving to 80",
          result is False and position(page) == 10 and bool(page.locator(STATUS).text_content()), "simulated")
    check("the second range is usable and clears the refusal",
          seek(page, 89.125) and position(page) == 89.125 and shows(page, STATUS, ""), "simulated")
    run(page, """Object.assign(testMedia, {time: 10, duration: Infinity, ranges: [[0, 20]]});
        testMedia.emit("durationchange", "timeupdate");""")
    result = seek(page, 1240)
    check("unknown duration does not turn an unreachable seek into a successful jump to 20",
          result is False and position(page) == 10 and bool(page.locator(STATUS).text_content()), "simulated")
    env.close()

    page = media()
    seek(page, 99.75)
    page.locator(PLAY).click()
    check("a paused fractional position before the end is not a replay",
          evaluate(page, "testMedia.starts") == [99.75], "simulated")
    env.close()

    # This page has no duration in its front matter.
    page = media(PILOT)
    run(page, """Object.assign(testMedia, {time: 0, ready: 0, duration: NaN, ranges: []});
        testMedia.emit("durationchange", "timeupdate");""")
    slider = page.locator(SEEK)
    disabled = slider.get_attribute("aria-disabled") == "true"
    if disabled and not evaluate(page, "document.querySelector('[data-podcast-player=seek]').disabled"):
        slider.focus()
        page.keyboard.press("PageUp")
    check("a disabled timeline cannot change the initial position with PageUp",
          not disabled or position(page) == 0, "simulated")
    env.close()

    page = media()
    run(page, """Object.assign(testMedia, {time: 0, ready: 0, duration: NaN, ranges: []});
        testMedia.emit("durationchange", "timeupdate");""")
    seek(page, 1240.5)
    run(page, """Object.assign(testMedia, {time: 0, ready: 4, duration: 14500, paused: false, ranges: [[0, 5]]});
        testMedia.emit("loadedmetadata", "canplay", "playing", "timeupdate");""")
    check("an initial request that the browser silently discarded has visible feedback",
          until(page, "document.querySelector('podcast-player [role=status]').textContent.trim().length > 0", 2)
          and position(page) == 0, "simulated")
    env.close()

    for ignore in (False, True):
        page = media()
        run(page, """Object.assign(testMedia, {time: 0, ready: 0, duration: NaN, ranges: []});
            testMedia.emit("durationchange", "timeupdate");""")
        evaluate(page, "testMedia.ignoreEarly = arg", ignore)
        seek(page, 120)
        seek(page, 1240.5)
        # Metadata arrives before the seekable range. The engine starts at zero.
        run(page, """const m = testMedia;
            Object.assign(m, {time: 0, ready: 1, duration: 14500});
            m.emit("durationchange", "loadedmetadata");
            Object.assign(m, {ready: 4, paused: false, ranges: [[0, 14500]]});
            m.emit("progress", "canplay", "playing", "timeupdate");""")
        check(f"latest early seek survives delayed ranges (early setter ignored: {ignore})",
              until(page, "Math.abs(audio.currentTime - 1240.5) < 0.01", 2), "simulated")
        env.close()

    page = media()
    slider = page.locator(SEEK)
    slider.focus()
    run(page, """const s = document.querySelector('[data-podcast-player=seek]');
        s.dispatchEvent(new PointerEvent("pointerdown", {pointerId: 7, button: 0, bubbles: true}));
        s.value = "70";
        s.dispatchEvent(new Event("input", {bubbles: true}));
        window.dispatchEvent(new Event("blur"));
        s.blur();""")
    slider.focus()
    page.keyboard.press("ArrowRight")
    check("losing the window during a drag does not lock out keyboard seeking",
          position(page) == 15, "simulated")


# A request before anything is loaded, and then metadata without ranges.
NOTHING = """Object.assign(testMedia, {time: 0, ready: 0, duration: NaN, ranges: []});
    testMedia.emit("durationchange", "timeupdate");"""
METADATA = """Object.assign(testMedia, {ready: 1, duration: 14500});
    testMedia.emit("durationchange", "loadedmetadata");"""


def pending_positions(env):
    media = functools.partial(simulated_media, env)
    for what, chosen in (
        ("before metadata", "audio.currentTime = CHOSEN; testMedia.seeking = true;" + METADATA),
        ("before the ranges", METADATA + "testMedia.time = CHOSEN; testMedia.seeking = true; testMedia.emit('seeking');"),
    ):
        wrong = []
        for x in (50, 0, 0.5, 1240.9):
            page = media()
            run(page, NOTHING)
            seek(page, 1240.5)
            run(page, chosen.replace("CHOSEN", str(x)) + """Object.assign(testMedia, {seeking: false, ready: 4, ranges: [[0, 14500]]});
                testMedia.emit("seeked", "progress", "canplay", "timeupdate");""")
            if position(page) != x or not shows(page, STATUS, ""):
                wrong.append(x)
            env.close()
        check(f"another script's choice {what} wins, without a message {wrong}", not wrong, "simulated")

    wrong = []
    for x in (50, 50.4, 0, 20.9):
        page = media()
        run(page, 'Object.assign(testMedia, {time: 50, ready: 1, ranges: []}); testMedia.emit("waiting", "progress")')
        accepted = seek(page, 20.5)
        run(page, f"Object.assign(testMedia, {{time: {x}, seeking: true}}); testMedia.emit('seeking');")
        run(page, """Object.assign(testMedia, {ready: 4, seeking: false, ranges: [[0, 100]]});
            testMedia.emit("seeked", "progress", "canplay", "timeupdate");""")
        if not accepted or position(page) != x:
            wrong.append(x)
        env.close()
    check(f"another script's seek while buffering wins over a pending one {wrong}", not wrong, "simulated")

    # The browser moves by itself when metadata arrives; that is one "seeking".
    # Any further one is a script's, even to the same position.
    for again, wanted, what in (
        (False, 1240.5, "the browser's own move keeps the early position"),
        (True, None, "a script's seek to where the browser went stays"),
    ):
        wrong = []
        for landed in (20, 0):
            page = media()
            run(page, NOTHING)
            seek(page, 1240.5)
            run(page, f"""Object.assign(testMedia, {{ready: 1, duration: 14500, ranges: [[0, {landed}]], time: {landed}, seeking: true}});
                testMedia.emit("durationchange", "loadedmetadata", "seeking");""")
            if again:
                run(page, 'testMedia.emit("seeking")')
            run(page, """Object.assign(testMedia, {ready: 4, seeking: false, ranges: [[0, 14500]]});
                testMedia.emit("seeked", "progress", "canplay", "timeupdate");""")
            if position(page) != (landed if wanted is None else wanted):
                wrong.append(landed)
            env.close()
        check(f"{what} {wrong}", not wrong, "simulated")

    page = media()
    run(page, 'Object.assign(testMedia, {time: 50, ready: 1, seeking: true, ranges: []})')
    accepted = seek(page, 20.5)
    run(page, """testMedia.emit("seeking");
        Object.assign(testMedia, {ready: 4, seeking: false, ranges: [[0, 100]]});
        testMedia.emit("seeked", "progress", "canplay");""")
    check("a seek that is under way does not replace a newer request", accepted and position(page) == 20.5, "simulated")
    env.close()

    # Writes of another script whose events have not arrived when the request is made.
    reachable = """Object.assign(testMedia, {ready: 4, seeking: false, ranges: [[0, 100]]});
        testMedia.emit("seeked", "progress", "canplay");"""
    waiting = 'Object.assign(testMedia, {time: 50, ready: 1, ranges: []}); testMedia.emit("waiting", "progress");'
    page = media()
    run(page, NOTHING)
    seek(page, 600)
    run(page, """Object.assign(testMedia, {ready: 1, duration: 14500, ranges: [[0, 9]], time: 9, seeking: true});
        testMedia.emit("durationchange", "loadedmetadata", "seeking");""")
    run(page, "testMedia.time = 1; testMedia.seeking = true; player.seek(12); testMedia.emit('seeking');")
    run(page, reachable.replace("[[0, 100]]", "[[0, 20]]"))
    check("a request after a write is kept when the event of an older one was handled", position(page) == 12, "simulated")
    env.close()

    page = media()
    run(page, waiting + """testMedia.time = 80; testMedia.seeking = true; player.seek(30);
        testMedia.emit("seeking", "seeking");""")
    run(page, reachable)
    check("a request after two writes is kept through both events", position(page) == 30, "simulated")
    env.close()

    # Once the event of a seek was handled, or the seek is over, a further one is a new write.
    page = media()
    run(page, waiting + """testMedia.time = 0; testMedia.seeking = true; player.seek(30); testMedia.emit("seeking");
        testMedia.seeking = false; testMedia.emit("seeked"); testMedia.seeking = true; testMedia.emit("seeking");""")
    run(page, reachable)
    check("a write to where a finished seek went wins", position(page) == 0, "simulated")
    env.close()

    page = media()
    run(page, waiting + """testMedia.time = 0; testMedia.seeking = true; testMedia.emit("seeking"); player.seek(30);
        testMedia.emit("seeking");""")
    run(page, reachable)
    check("a write to where a handled seek under way goes wins", position(page) == 0, "simulated")
    env.close()

    page = media()
    run(page, NOTHING)
    seek(page, 0)
    run(page, METADATA)
    seek(page, 30)
    run(page, 'testMedia.time = 0; testMedia.seeking = true; testMedia.emit("seeking");')
    run(page, reachable)
    check("after an early position of 0, a write to 0 wins", position(page) == 0, "simulated")
    env.close()

    page = media()
    run(page, waiting)
    seek(page, 20)
    run(page, """const next = player.nextSibling, parent = player.parentNode; player.remove();
        testMedia.time = 50.4; testMedia.seeking = true; parent.insertBefore(player, next);""")
    run(page, reachable)
    check("removed and added again during another script's seek, that seek wins", position(page) == 50.4, "simulated")
    env.close()

    # An exact position is not taken as reached a little before it.
    wrong = []
    for what, first in (
        ("seeking", "ranges: [[0, 19.9]], time: 19.9, seeking: true"),
        ("no ranges yet", "ranges: [], time: 20"),
    ):
        page = media()
        run(page, NOTHING)
        seek(page, 20.05)
        run(page, f"""Object.assign(testMedia, {{ready: 1, duration: 100, {first}}});
            testMedia.emit("durationchange", "loadedmetadata");
            if (testMedia.seeking) testMedia.emit("seeking");
            Object.assign(testMedia, {{ready: 4, seeking: false, ranges: [[0, 20], [20.05, 100]]}});
            testMedia.emit("progress", "canplay");""")
        if position(page) != 20.05:
            wrong.append(what)
        env.close()
    check(f"a pending position in a later range is reached exactly {wrong}", not wrong, "simulated")

    page = media()
    run(page, NOTHING)
    seek(page, 1240.5)
    # The browser starts at 0.
    run(page, METADATA + """Object.assign(testMedia, {time: 0, ready: 4, ranges: [[0, 20]]});
        testMedia.emit("progress", "canplay");""")
    said = shows(page, STATUS, strings(page)["unseekable"])
    run(page, 'testMedia.ranges = [[0, 14500]]; testMedia.emit("progress", "canplay", "timeupdate");')
    check("a rejected early position is reported, and more data makes no late jump",
          said and position(page) == 0, "simulated")
    env.close()

    page = media()
    # Without data for a while, in the middle of the recording.
    run(page, 'Object.assign(testMedia, {time: 50, ready: 1, ranges: []}); testMedia.emit("waiting", "progress")')
    accepted = seek(page, 49.25)
    run(page, 'Object.assign(testMedia, {ready: 4, ranges: [[0, 100]]}); testMedia.emit("progress", "canplay")')
    check("a short way back is applied once ranges are there", accepted and position(page) == 49.25, "simulated")
    env.close()

    page = media()
    run(page, NOTHING)
    seek(page, 1240.5)
    run(page, METADATA + 'testMedia.ranges = [[0, 0]]; testMedia.time = 0; testMedia.emit("progress")')
    newer = seek(page, 0)
    run(page, 'Object.assign(testMedia, {ready: 4, ranges: [[0, 14500]]}); testMedia.emit("progress", "canplay")')
    check("a newer request replaces the one that still waits", newer and position(page) == 0, "simulated")
    env.close()

    env.server.css = ":root { --podcast-player: none }"
    page = media(wait=False)
    run(page, NOTHING)
    accepted = seek(page, 1240.5)
    run(page, METADATA + """testMedia.time = 0; Object.assign(testMedia, {ready: 4, ranges: [[0, 14500]]});
        testMedia.emit("progress", "canplay");""")
    check("with the native control, a position is applied once ranges are there",
          accepted and position(page) == 1240.5 and not page.query_selector(PANEL), "simulated")


def range_edges(env):
    page = simulated_media(env)
    run(page, 'testMedia.ranges = [[0.03, 20], [80.05, 90.5]]; testMedia.emit("progress")')
    wrong = []
    for wanted, reached in ((0, 0.03), (20.08, 20), (79.96, 80.05), (80.05, 80.05), (85.125, 85.125), (90.5, 90.5),
                            (90.56, 90.5), (20.2, None), (79.9, None), (90.7, None)):
        run(page, "testMedia.time = 10")
        if (seek(page, wanted), position(page)) != (reached is not None, 10 if reached is None else reached):
            wrong.append(wanted)
    check(f"edges and fractions of each range, with 0.1 s of slack {wrong}", not wrong, "simulated")

    run(page, 'testMedia.ranges = [[0, 99.2]]; testMedia.emit("progress")')
    wrong = [w for w in (99.9, 100, 500) if not (seek(page, w) and position(page) == 99.2)]
    check(f"a range that ends just before the length counts as reaching it {wrong}", not wrong, "simulated")

    run(page, 'Object.assign(testMedia, {time: 10, duration: Infinity, ranges: [[0, 20], [80, 100]]})')
    check("infinite duration: a position inside a range is taken exactly, one beyond is not",
          seek(page, 85.5) and position(page) == 85.5 and seek(page, 100.5) is False and position(page) == 85.5, "simulated")

    run(page, 'Object.assign(testMedia, {time: 10, ranges: [[0, Infinity]], buffered: [[0, 20]]})')
    check("endless range: only what is loaded can be reached",
          seek(page, 12000) is False and position(page) == 10 and seek(page, 19.5) and position(page) == 19.5, "simulated")
    run(page, 'testMedia.ranges = []; testMedia.buffered = null; testMedia.time = 10; testMedia.writes = []; testMedia.emit("progress")')
    run(page, "document.querySelector('[data-podcast-skip=\"30\"]').click()")
    check("a disabled skip button does nothing", evaluate(page, "testMedia.writes") == []
          and page.locator("[data-podcast-skip='30']").get_attribute("aria-disabled") == "true", "simulated")

    run(page, 'Object.assign(testMedia, {time: 99.75, duration: 100, ranges: [[0, 100]]}); testMedia.emit("timeupdate")')
    texts = strings(page)
    paused = shows(page, PLAY + " span", texts["play"])
    run(page, 'testMedia.time = 100; testMedia.emit("timeupdate")')
    check("paused just before the end says Play, at the end Play again",
          paused and shows(page, PLAY + " span", texts["replay"]), "simulated")

    run(page, """Object.assign(testMedia, {duration: 100, buffered: null,
        ranges: [[0, 20], [20.05, 30], [30.15, 99.5], [99.8, 100]]}); testMedia.emit("progress")""")
    wrong = []
    for wanted, reached in ((20.05, 20.05), (20.08, 20.08), (30.1, 30.15), (99.55, 99.5), (99.65, None), (99.75, 99.8),
                            (99.9, 99.9), (100, 100), (500, 100)):
        run(page, "testMedia.time = 10")
        if (seek(page, wanted), position(page)) != (reached is not None, 10 if reached is None else reached):
            wrong.append(wanted)
    check(f"a position inside a later range counts before one that is only close {wrong}", not wrong, "simulated")


# Each of the ways in which a listener can use the timeline.
USE_TIMELINE = """(() => { const s = document.querySelector('[data-podcast-player=seek]');
    const pointer = type => s.dispatchEvent(new PointerEvent(type, {pointerId: 3, button: 0, bubbles: true}));
    s.value = "70"; s.dispatchEvent(new Event("input")); const back = s.value;
    s.value = "70"; s.dispatchEvent(new Event("change"));
    pointer("pointerdown"); s.value = "70"; s.dispatchEvent(new Event("input")); pointer("pointerup");
    s.dispatchEvent(new Event("change"));
    return [back, s.value]; })()"""


def disabled_timeline(env):
    for what, path, state, held in (
        ("without a length", PILOT, NOTHING, "0"),
        ("without ranges", LONG, 'testMedia.ranges = []; testMedia.emit("progress", "timeupdate");', "10"),
    ):
        page = simulated_media(env, path)
        run(page, state)
        slider = page.locator(SEEK)
        disabled = slider.get_attribute("aria-disabled") == "true"
        run(page, "testMedia.writes = []")
        handle = evaluate(page, USE_TIMELINE)
        slider.focus()
        for key in ("Home", "End", "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "PageUp", "PageDown"):
            page.keyboard.press(key)
        page.wait_for_timeout(100)  # a release is taken after a moment
        check(f"disabled timeline {what}: input, pointer and keys seek nothing, the handle goes back",
              disabled and handle == [held, held] and slider.input_value() == held
              and evaluate(page, "testMedia.writes") == [], "simulated")
        if path == PILOT:
            check("seek() before loading is not limited by a disabled timeline",
                  seek(page, 30) and position(page) == 30, "simulated")
        env.close()


INTERRUPTIONS = {
    "window blur": "window.dispatchEvent(new Event('blur'))",
    "slider blur": "s.blur()",
    "pointercancel": "s.dispatchEvent(new PointerEvent('pointercancel', {pointerId: 7, bubbles: true}))",
    "lost pointer capture": "s.dispatchEvent(new PointerEvent('lostpointercapture', {pointerId: 7, bubbles: true}))",
    "context menu": "s.dispatchEvent(new MouseEvent('contextmenu', {button: 2, bubbles: true}))",
    "hidden page": """Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => 'hidden'});
        document.dispatchEvent(new Event('visibilitychange')); delete document.visibilityState""",
}


def interrupted_gestures(env):
    elapsed = "[data-podcast-player=elapsed]"
    for what, interrupt in INTERRUPTIONS.items():
        page = simulated_media(env)
        page.locator(SEEK).focus()
        late = """s.value = '80'; s.dispatchEvent(new Event('input'));
            s.dispatchEvent(new PointerEvent('pointerup', {pointerId: 7, bubbles: true}));
            s.dispatchEvent(new Event('change'));"""
        # After pointercancel the gesture is over: only events of the same task belong to it.
        at_once = late if what == "pointercancel" else ""
        run(page, f"""const s = window.__slider = document.querySelector('{SEEK}');
            s.dispatchEvent(new PointerEvent('pointerdown', {{pointerId: 7, button: 0, bubbles: true}}));
            s.value = '70'; s.dispatchEvent(new Event('input'));
            {interrupt};
            {at_once}
            testMedia.time = 33; testMedia.emit('timeupdate');""")
        live = shows(page, elapsed, "0:33", 2)
        run(page, "const s = __slider;" + ("" if at_once else late))
        page.wait_for_timeout(100)
        dropped = evaluate(page, "testMedia.writes") == [] and shows(page, elapsed, "0:33", 2)
        page.locator(SEEK).focus()
        page.keyboard.press("ArrowRight")
        keyed = position(page) == 38
        page.locator(SEEK).click()  # in the middle
        gesture = until(page, "Math.abs(audio.currentTime - 50) < 3", 3)
        check(f"{what} during a drag: live time {live}, nothing committed {dropped}, keys {keyed}, next gesture {gesture}",
              live and dropped and keyed and gesture, "simulated")
        env.close()


def failures(env):
    for scenario in (refused_and_missing, connection_cut, waiting, durations, quiet, interrupted):
        scenario(env)
        env.close()


def seeking(env):
    for scenario in (early_choices, seek_regressions, pending_positions, range_edges, disabled_timeline, interrupted_gestures):
        scenario(env)
        env.close()


# --- Layout and integration -----------------------------------------------

# The contrast of each text against the backgrounds painted below it.
CONTRAST = """(() => {
    const c = document.createElement('canvas').getContext('2d', {willReadFrequently: true});
    const paint = value => { c.fillStyle = value; c.fillRect(0, 0, 1, 1); };
    const light = () => { const [r, g, b] = [...c.getImageData(0, 0, 1, 1).data].slice(0, 3).map(v => { v /= 255;
        return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
    return [...document.querySelectorAll('.podcast-player :is(span, select)')]
        .filter(e => (e.value || e.textContent).trim() && e.getBoundingClientRect().width > 2).map(e => {
            const chain = []; for (let n = e; n; n = n.parentElement) chain.unshift(n);
            paint('white'); chain.forEach(n => paint(getComputedStyle(n).backgroundColor));
            const back = light(); paint(getComputedStyle(e).color); const front = light();
            return (Math.max(front, back) + 0.05) / (Math.min(front, back) + 0.05); });
})()"""


def fits(page, what, width):
    """No horizontal overflow; the controls are inside and at least 24 px."""
    wrong = evaluate(page, """[...document.querySelectorAll('.podcast-player :is(button, select, input)')]
        .filter(e => e.getClientRects().length).filter(e => { const r = e.getBoundingClientRect();
            return r.left < 0 || r.right > arg || Math.min(r.width, r.height) < 24; })
        .map(e => e.dataset.podcastPlayer || e.dataset.podcastSkip)""", width)
    overflow = evaluate(page, "document.documentElement.scrollWidth - document.documentElement.clientWidth")
    check(f"{what}: no overflow ({overflow} px), targets inside and at least 24 px {wrong}", overflow <= 0 and not wrong)


def accessible(page, what):
    """Names of the controls, and a tab order that follows their places."""
    snapshot = page.locator(PANEL).aria_snapshot()
    unnamed = re.findall(r"- (?:button|slider|combobox|region)\b(?! \").*", snapshot)
    check(f"{what}: every control has a name {unnamed}", not unnamed and "- slider" in snapshot)
    page.locator(PLAY).focus()
    stops = []
    while len(stops) < 12 and (stop := evaluate(page, """(() => { const e = document.activeElement;
            if (!e.closest('.podcast-player')) return null;
            const r = e.getBoundingClientRect(), y = e.closest('[data-podcast-compact]') ? 0 : scrollY;
            return [e.dataset.podcastPlayer || e.dataset.podcastSkip, r.top + r.height / 2 + y, r.left]; })()""")):
        stops.append(stop)
        page.keyboard.press("Tab")
    wrong = [(a[0], b[0]) for a, b in zip(stops, stops[1:])
             if not (b[1] > a[1] + 16 or (abs(b[1] - a[1]) <= 16 and b[2] > a[2]))]
    check(f"{what}: tab order is the visual order {wrong}", len(stops) > 3 and not wrong)


def both_views(env, path, look, **options):
    page = env.open(path, **options)
    look(page, "full")
    play(page)
    reach_end(page)
    look(page, "compact")
    env.close()


def layout(env):
    for path, language in ((LONG, "en"), (RUSSIAN, "ru")):
        for width in (320, 1280):
            def look(page, view):
                fits(page, f"{language} {width} {view}", width)
                accessible(page, f"{language} {width} {view}")
                run(page, "document.activeElement.blur()")

            both_views(env, path, look, width=width, height=700)
        env.server.css = "html { font-size: 200% }"
        both_views(env, path, lambda page, view: fits(page, f"200% text, {language} 320 {view}", 320), width=320)

    def contrast(page, view):
        weak = [round(ratio, 2) for ratio in evaluate(page, CONTRAST) if ratio < 4.5]
        check(f"dark, {view}: text contrast is at least 4.5 {weak}", not weak)

    both_views(env, LONG, contrast, width=320, color_scheme="dark")
    if env.shots:
        screenshots(env)
    integration(env)


def screenshots(env):
    for path, language, width, scheme in ((path, language, width, scheme) for path, language in ((LONG, "en"), (RUSSIAN, "ru"))
                                          for width in (375, 1280) for scheme in ("light", "dark")):
        def shoot(page, view):
            if view == "full":
                page.locator("podcast-player").scroll_into_view_if_needed()
            run(page, "document.activeElement.blur()")
            page.screenshot(path=f"{env.shots}/{env.engine}-{language}-{width}-{scheme}-{view}.png")

        both_views(env, path, shoot, width=width, height=700, color_scheme=scheme)


def integration(env):
    for what, path in (("archive", "/radio/@example-show/episodes/"), ("show page", "/radio/@example-show/")):
        env.open(path, wait=False).wait_for_timeout(500)
        check(f"{what}: neither player file nor recording is requested",
              not env.server.media() and not any("/podcasts/player." in p for p in env.server.log))
        env.close()
    page = env.open("/radio/@example-show/follow/", wait=False)
    if env.engine == "chromium":
        page.context.grant_permissions(["clipboard-read", "clipboard-write"], origin=ORIGIN)
    button = page.locator("[data-podcast-copy]").first
    button.click()
    check("the copy button still works",
          shows(page, "[data-podcast-follow] [role=status]", button.get_attribute("data-podcast-copied")))


# --- Links to a time ------------------------------------------------------

ELAPSED = "[data-podcast-player=elapsed]"
# Records the seeks that follow, also those of the position script.
WRAP = """window.__calls = []; const original = player.seek;
    player.seek = function (value) { __calls.push(value); return original.call(this, value); };"""


def paused_at(page, seconds):
    return until(page, f"audio.paused && Math.abs(player.position - {seconds}) < 0.01", 5)


def opening(env):
    server = env.server
    page = env.open(LONG + "#t=1240.5")
    page.wait_for_timeout(700)
    check("#t=1240.5: paused there before any action, shown as 0:20:40, no media request",
          paused_at(page, 1240.5) and shows(page, ELAPSED, "0:20:40") and evaluate(page, "__seeks") == [1240.5]
          and not server.media())
    check("#t=1240.5: Play plays from there", play(page, 1240.7) and position(page) < 1250)
    env.close()

    page = env.open(LONG + "#t=0")
    check("#t=0: followed, paused at the start",
          paused_at(page, 0) and evaluate(page, "__seeks") == [0] and shows(page, ELAPSED, "0:00:00") and not server.media())
    env.close()

    page = env.open(LONG + "#t=14450")
    check("#t=14450, beyond the stated length: paused there", paused_at(page, 14450) and shows(page, ELAPSED, "4:00:50"))
    check("#t=14450: plays there", play(page, 14450.2) and position(page) < 14460)
    env.close()

    page = env.open(LONG + "#t=99999")
    accepted = paused_at(page, 99999)
    page.locator(PLAY).click()
    # The recording is a little over 14500 s long.
    there = until(page, "audio.currentTime > 14499", 15)
    page.wait_for_timeout(3000)
    check("#t=99999: Play goes to the end of the recording, without a message or an error",
          accepted and there and position(page) > 14499 and shows(page, STATUS, "") and not env.errors)
    # Firefox only estimates the length of this file, and may go on counting past
    # the real end up to that estimate. It does so without the player too.
    ended = evaluate(page, "audio.ended")
    if env.engine == "chromium" or ended:
        replay = ended and shows(page, PLAY + " span", strings(page)["replay"])
        page.locator(PLAY).click()
        check("#t=99999: at the end Play again is offered and starts over",
              replay and until(page, "!audio.paused && audio.currentTime > 0.2 && audio.currentTime < 5", 5))
    else:
        check("#t=99999: still counting at the estimated end, another position can be chosen and plays",
              seek(page, 100) and until(page, "!audio.paused && audio.currentTime > 100.3 && audio.currentTime < 110", 10))
    env.close()


INVALID = ("t=", "t=-5", "t=+5", "t=1e3", "t=Infinity", "t=1240abc", "t=1:20", "t=1,5", "t=5&t=6", "t=5.", "t=.5",
           "t=NaN", "t=" + "9" * 400, "T=5", "t=%35")


def invalid_fragments(env):
    wrong = []
    for fragment in INVALID:
        page = env.open(LONG + "#" + fragment)
        page.wait_for_timeout(200)
        if evaluate(page, "[__seeks, audio.currentTime, audio.paused]") != [[], 0, True] or env.server.media() or env.errors:
            wrong.append(fragment[:12])
        env.close()
    check(f"invalid fragments do nothing when the page is opened {wrong}", not wrong)

    page = env.open(LONG)
    seek(page, 100)
    run(page, WRAP)
    wrong = []
    for fragment in INVALID:
        evaluate(page, "location.hash = arg", fragment)
        page.wait_for_timeout(100)
        if evaluate(page, "__calls.length || audio.currentTime !== 100"):
            wrong.append(fragment[:12])
            run(page, "__calls = []; audio.currentTime = 100")
    check(f"invalid fragments do nothing in the open page {wrong}", not wrong and not env.errors)
    env.close()

    page = env.open(LONG + "#main-content")
    page.wait_for_timeout(300)
    check("an ordinary anchor: its target is scrolled to as usual, no seek",
          evaluate(page, "!!document.querySelector('#main-content:target') && scrollY > 0"
                         " && Math.abs(document.querySelector('#main-content').getBoundingClientRect().top) < 2")
          and evaluate(page, "__seeks") == [] and position(page) == 0)


def late_position_script(env):
    server = env.server
    for what, act, wanted in (
        ("a position chosen with seek()", "player.seek(600)", 600),
        ("the start chosen with seek()", "player.seek(0)", 0),
        ("a position written to the element", "audio.currentTime = 600", 600),
        ("playback that has begun", None, None),
        ("nothing done", "", 1240.5),
    ):
        server.fault("/podcasts/position.", "delay", 3, suffix=".js")
        page = env.open(LONG + "#t=1240.5", wait=False, goto="commit")
        page.wait_for_selector("audio", state="attached")
        ready = until(page, "!!player && typeof player.seek === 'function'", 2)
        if act is None:
            # The player is already shown: only the link script is late.
            ready = play(page, 0.3) and ready
        elif act:
            run(page, act)
        early = not evaluate(page, "audio.hasAttribute('data-podcast-position')")
        ran = until(page, "audio.hasAttribute('data-podcast-position')", 10)
        page.wait_for_selector(PANEL, state="attached")
        page.wait_for_timeout(500)
        if wanted is None:
            kept = evaluate(page, "!audio.paused && audio.currentTime > 0.5 && audio.currentTime < 30")
        else:
            kept = paused_at(page, wanted)
        check(f"late position script, {what}: {'the link is applied' if act == '' else 'not moved by the link'}",
              ready and early and ran and kept)
        env.close()


def missing_parts(env):
    server = env.server
    server.fault("/podcasts/position.", "404", suffix=".js")
    page = env.open(LONG + "#t=1240.5")
    page.wait_for_timeout(300)
    check("position.js missing: the link is not followed, the player works",
          position(page) == 0 and seek(page, 100) and play(page, 100.2) and not env.errors)
    env.close()

    server.fault("/podcasts/player.", "404", suffix=".js")
    env.expect_errors = True
    page = env.open(LONG + "#t=1240.5", wait=False)
    page.wait_for_timeout(300)
    check("player.js missing: the link sets the position of the native control",
          evaluate(page, "audio.controls && audio.paused && audio.currentTime === 1240.5") and not page.query_selector(PANEL))
    run(page, "audio.focus()")
    page.keyboard.press("Space")
    check("player.js missing: the native control plays from there",
          until(page, "!audio.paused && audio.currentTime > 1240.7 && audio.currentTime < 1250", 15))
    run(page, "location.hash = '#t=300'")
    check("player.js missing: a change of the link is followed", near(page, 300, 5) and not env.errors)
    env.close()

    server.css = ":root { --podcast-player: none }"
    page = env.open(LONG + "#t=1240.5", wait=False)
    page.wait_for_timeout(300)
    check("native control wanted by the theme: the link works through seek()",
          evaluate(page, "audio.controls && audio.paused && Math.abs(audio.currentTime - 1240.5) < 0.01")
          and evaluate(page, "__seeks") == [1240.5] and not page.query_selector(PANEL))
    env.close()


def newest_wins(env):
    server = env.server
    for what, act in (("seek()", "player.seek(2000)"), ("link", "location.hash = '#t=2000'"),
                      ("write of another script", "audio.currentTime = 2000")):
        stall = server.fault(".mp3", "stall")
        page = env.open(LONG + "#t=1240.5")
        page.locator(PLAY).click()
        page.wait_for_timeout(500)
        waiting = evaluate(page, "audio.readyState === 0")
        run(page, act)
        page.wait_for_timeout(200)
        stall["release"].set()
        server.faults.remove(stall)
        there = until(page, "!audio.paused && audio.currentTime > 2000.3 && audio.currentTime < 2015", 15)
        page.wait_for_timeout(700)
        check(f"metadata after a newer {what}: the newest position wins",
              waiting and there and 2000 < position(page) < 2015)
        env.close()


# --- History --------------------------------------------------------------

def followed(page, wanted):
    """Exactly these seeks since the last call, also a moment later."""
    until(page, f"__calls.length >= {len(wanted)}", 3)
    page.wait_for_timeout(300)
    calls = evaluate(page, "__calls.splice(0)")
    return calls == wanted


def steps(env):
    page = env.open(LONG)
    run(page, WRAP)
    for playing in (False, True):
        state = "!audio.paused" if playing else "audio.paused"
        if playing:
            play(page, 0)
        one = []
        for move, wanted in (
            (lambda: run(page, "location.hash = '#t=100'"), 100), (lambda: run(page, "location.hash = '#t=200'"), 200),
            (page.go_back, 100), (page.go_forward, 200),
        ):
            move()
            if not (followed(page, [wanted]) and near(page, wanted, 5) and evaluate(page, state)):
                one.append(wanted)
        check(f"two links, Back and Forward while {'playing' if playing else 'paused'}: one seek each, "
              f"{'plays on' if playing else 'stays paused'} {one}", not one)
        run(page, "audio.pause(); history.replaceState(null, '', location.pathname)")
    env.close()

    page = env.open(LONG)
    run(page, WRAP)
    play(page, 0)
    run(page, "location.hash = '#t=100'")
    followed(page, [100])
    for what, move in (
        ("Back to no hash", page.go_back),
        ("an empty hash", lambda: run(page, "location.hash = ''")),
        ("an ordinary anchor", lambda: run(page, "location.hash = '#main-content'")),
        ("a malformed link", lambda: run(page, "location.hash = '#t=abc'")),
    ):
        before = position(page)
        move()
        check(f"{what} while playing: no seek, playback goes on",
              followed(page, []) and until(page, f"!audio.paused && audio.currentTime > {before + 0.3}", 3)
              and position(page) < before + 5)


def anchors(env):
    page = env.open(LONG)
    run(page, """const a = document.createElement('a'); a.id = 'jump'; a.href = '#t=300'; a.textContent = 'five minutes';
        document.querySelector('main').prepend(a);""")
    run(page, WRAP)
    play(page, 0)
    link = page.locator("#jump")
    link.click()
    check("a link to a time in the page seeks, and playback goes on",
          followed(page, [300]) and near(page, 300, 5) and evaluate(page, "!audio.paused && location.hash === '#t=300'"))
    until(page, "audio.currentTime > 302", 10)
    entries = evaluate(page, "history.length")
    link.click()
    check("the same link clicked again seeks again, without a new history entry",
          followed(page, [300]) and near(page, 300, 3) and evaluate(page, "history.length") == entries
          and evaluate(page, "!audio.paused"))

    until(page, "audio.currentTime > 301", 10)
    for what, options, prepare in (
        ("Control", {"modifiers": ["Control"]}, ""), ("Meta", {"modifiers": ["Meta"]}, ""),
        ("Shift", {"modifiers": ["Shift"]}, ""), ("target=_blank", {}, "a.target = '_blank'"),
        ("download", {}, "a.removeAttribute('target'); a.setAttribute('download', '')"),
        ("preventDefault by another handler", {},
         "a.removeAttribute('download'); a.addEventListener('click', e => e.preventDefault())"),
    ):
        run(page, f"const a = document.querySelector('#jump'); {prepare}")
        before = position(page)
        link.click(**options)
        check(f"click with {what}: no seek in this page", followed(page, []) and position(page) > before)
        page.bring_to_front()
    env.close()

    page = env.open(LONG)
    run(page, WRAP)
    run(page, "location.hash = '#t=100'; location.hash = '#t=200';")
    check("two changes in one task: a single seek, to the last one", followed(page, [200]) and paused_at(page, 200))


def no_history(env):
    page = env.open(LONG)
    state = "[history.length, location.href]"
    before = evaluate(page, state)
    play(page)
    page.locator(SEEK).focus()
    for key in ("ArrowRight", "PageUp", "End", "Home"):
        page.keyboard.press(key)
    r = box(page, SEEK)
    page.mouse.click(r["x"] + r["width"] * 0.5, r["y"] + r["height"] / 2)
    moved = until(page, "audio.currentTime > 1000", 5)
    check("playing and the slider change neither the address nor the history", moved and evaluate(page, state) == before)


def reload_and_back(env):
    page = env.open(LONG + "#t=1240.5")
    play(page, 1241)
    page.reload()
    page.wait_for_selector(PANEL, state="attached")
    check("reload of a link: paused at its time again", paused_at(page, 1240.5) and shows(page, ELAPSED, "0:20:40"))
    seek(page, 900)
    run(page, "addEventListener('pageshow', event => window.__persisted = event.persisted)")
    page.goto(ORIGIN + PILOT)
    page.go_back(wait_until="commit")
    page.wait_for_selector(PANEL, state="attached")
    page.wait_for_timeout(700)
    restored = evaluate(page, "window.__persisted === true")
    check(f"leave and go back (restored from cache: {restored}): "
          + ("the position stays" if restored else "paused at the time of the link"), paused_at(page, 900 if restored else 1240.5))
    env.close()

    page = env.open(LONG + "#t=100")
    seek(page, 900)
    run(page, WRAP)
    cached = """dispatchEvent(new PageTransitionEvent('pagehide', {persisted: true})); %s
        dispatchEvent(new PageTransitionEvent('pageshow', {persisted: true}));"""
    run(page, cached % "")
    check("back from the cache at the same time: nothing happens", followed(page, []) and position(page) == 900, "simulated")
    run(page, cached % "history.replaceState(null, '', '#t=200');")
    check("back from the cache at another time: followed once", followed(page, [200]) and paused_at(page, 200), "simulated")


def links(env):
    for scenario in (opening, invalid_fragments, late_position_script, missing_parts, newest_wins, steps, anchors,
                     no_history, reload_and_back):
        scenario(env)
        env.close()


# --- Copied links ---------------------------------------------------------

COPY, COPIED, LINK, CLOSE = (f"[data-podcast-player={n}]" for n in ("copy", "copied", "link", "close"))
FIELD = ".podcast-player-link"
# The clipboard: each write waits until the test settles it.
HELD = """window.__copies = []; navigator.clipboard.writeText = text =>
    new Promise((resolve, reject) => __copies.push({text, resolve, reject}));"""
TAKEN = "window.__copies = []; navigator.clipboard.writeText = text => (__copies.push({text}), Promise.resolve());"
REFUSED = "navigator.clipboard.writeText = () => Promise.reject(new DOMException('no', 'NotAllowedError'));"
BROKEN = {
    "rejects": REFUSED,
    "throws": "navigator.clipboard.writeText = () => { throw new Error('no'); };",
    "is missing": "Object.defineProperty(navigator, 'clipboard', {configurable: true, value: undefined});",
}


def allow_clipboard(env, page):
    if env.engine == "chromium":
        page.context.grant_permissions(["clipboard-read", "clipboard-write"], origin=ORIGIN)


def pasted(env, page):
    """What the clipboard holds. Firefox does not let a script read it, but it pastes."""
    if env.engine == "chromium":
        return page.evaluate("() => navigator.clipboard.readText()")
    run(page, "const area = document.createElement('textarea'); area.id = 'paste'; document.body.append(area); area.focus();")
    page.keyboard.press("Control+v")
    page.wait_for_timeout(100)
    return evaluate(page, "(() => { const area = document.querySelector('#paste'), v = area.value; area.remove(); return v; })()")


def copied_text(page, seconds):
    return strings(page)["copied"].replace("{position}", evaluate(page, "player.words(arg)", seconds))


def real_copies(env):
    for what, path, opened, words in (
        ("long", LONG, LONG + "?utm_source=x&token=y#t=5", "Link copied: 20 minutes 40 seconds."),
        ("Russian", RUSSIAN, RUSSIAN, "Ссылка скопирована: 20 минут 40 секунд."),
        ("short local", PILOT, PILOT, None),
    ):
        page = env.open(opened)
        allow_clipboard(env, page)
        wanted = 1240.567 if words else 0.25
        seek(page, wanted)
        url = ORIGIN + evaluate(page, "location.pathname") + f"#t={wanted}"
        page.locator(COPY).click()
        said = shows(page, COPIED, copied_text(page, wanted)) and (words is None or shows(page, COPIED, words))
        got = pasted(env, page)
        check(f"{what}: the button copies the address of the page with the position, no query ({got})",
              got == url and url == ORIGIN + path + f"#t={wanted}")
        check(f"{what}: the message names the time in words, the other live region stays empty",
              said and shows(page, STATUS, "") and evaluate(page, f"document.querySelector('{FIELD}').hidden"))
        env.close()
        if words:
            page = env.open(got.removeprefix(ORIGIN))
            check(f"{what}: the copied link opens paused at that time in a new context, and plays from there",
                  paused_at(page, wanted) and play(page, wanted + 0.2) and position(page) < wanted + 10)
            env.close()


def shared_positions(env):
    page = env.open(LONG + "#t=1240.5")
    run(page, TAKEN)
    page.locator(COPY).click()
    check("before the first playback, the accepted time of a link is shared, and nothing is requested",
          evaluate(page, "__copies.map(c => c.text)") == [ORIGIN + LONG + "#t=1240.5"] and not env.server.media(), "simulated")
    seek(page, 600)
    page.locator(COPY).click()
    check("before the first playback, an accepted seek is shared",
          evaluate(page, "__copies[1].text") == ORIGIN + LONG + "#t=600", "simulated")

    seek(page, 1450)
    play(page, 1450.1)
    page.locator(PLAY).click()
    seek(page, 1450)
    until(page, "!audio.seeking")
    r = box(page, SEEK)
    y = r["y"] + r["height"] / 2
    page.mouse.move(r["x"] + r["width"] * 0.1, y)
    page.mouse.down()
    page.mouse.move(r["x"] + r["width"] * 0.5, y, steps=5)
    previews = until(page, f"document.querySelector('{ELAPSED}').textContent > '1:50'", 2)
    run(page, f"document.querySelector('{COPY}').click()")
    check("during a drag, the last committed position is shared",
          previews and evaluate(page, "__copies[2].text") == ORIGIN + LONG + "#t=1450", "simulated")
    page.mouse.up()
    env.close()

    # No fixture has a path with escaped characters.
    page = env.open(RUSSIAN)
    run(page, "history.replaceState(null, '', '/radio/ru/выпуск №1/?q=1#x')")
    path = evaluate(page, "location.pathname")
    check(f"an escaped path is kept as the address has it ({path})",
          "%D0%B2" in path and "%20" in path and evaluate(page, "player.link(5)") == ORIGIN + path + "#t=5", "simulated")


def link_values(env):
    page = env.open(LONG)
    # 1.0005 * 1000 is 1000.5 in floating point, so it is rounded up.
    got = evaluate(page, "[0, 1.0005, 1240.5675, -3, NaN, '', null, 'x', Infinity, 1e300, '12.5'].map(v => player.link(v))")
    base = ORIGIN + LONG + "#t="
    wanted = [base + "0", base + "1.001", base + "1240.568", base + "0", None, None, None, None, None, None, base + "12.5"]
    check(f"link() rounds to milliseconds, and gives null for what is not a position {got}", got == wanted)
    env.close()
    wrong = []
    for url in sorted(set(filter(None, got))):
        page = env.open(url.removeprefix(ORIGIN))
        if not paused_at(page, float(url.split("=")[-1])):
            wrong.append(url)
        env.close()
    check(f"each address of link() opens at its time {wrong}", not wrong)


def unchanged(page):
    return evaluate(page, "[location.href, scrollX, scrollY, history.length, document.activeElement.outerHTML]")


def late_success(env):
    page = env.open(LONG, height=400)
    run(page, HELD)
    seek(page, 1240.567)
    page.locator(COPY).focus()
    before = unchanged(page)
    page.keyboard.press("Enter")
    page.wait_for_timeout(500)
    quiet_before = shows(page, COPIED, "") and evaluate(page, f"document.querySelector('{FIELD}').hidden && __copies.length === 1")
    run(page, "__copies[0].resolve()")
    check("no message until the write has succeeded, then it is shown",
          quiet_before and shows(page, COPIED, copied_text(page, 1240.567)), "simulated")
    check("copying leaves the address, scroll position, history and focus as they were",
          unchanged(page) == before and shows(page, STATUS, "")
          and page.locator(COPIED).get_attribute("role") == "status", "simulated")

    for what, first, second, success in (
        ("success", "resolve", "reject", False), ("failure", "reject", "resolve", True),
    ):
        run(page, "__copies = []")
        page.locator(COPY).click()
        page.locator(COPY).click()
        run(page, f"__copies[1].{'resolve' if success else 'reject'}()")
        wanted = copied_text(page, 1240.567) if success else strings(page)["uncopied"]
        reported = shows(page, COPIED, wanted)
        run(page, f"__copies[0].{'reject' if success else 'resolve'}()")
        page.wait_for_timeout(500)
        check(f"of two quick copies only the last one reports, when the first ends later in {what}",
              reported and shows(page, COPIED, wanted)
              and evaluate(page, f"document.querySelector('{FIELD}').hidden") == success, "simulated")


def failed_copies(env):
    hidden = f"document.querySelector('{FIELD}').hidden"
    for what, broken in BROKEN.items():
        page = env.open(LONG)
        run(page, broken)
        seek(page, 1240.567)
        page.locator(COPY).click()
        address = ORIGIN + LONG + "#t=1240.567"
        check(f"writeText {what}: a field with the same link and a message, no script error",
              shows(page, COPIED, strings(page)["uncopied"]) and page.locator(LINK).is_visible()
              and page.locator(LINK).input_value() == address and shows(page, STATUS, "") and not env.errors, "simulated")
        page.locator(LINK).focus()
        check(f"writeText {what}: focusing the field selects the whole link",
              evaluate(page, f"(f => [f.selectionStart, f.selectionEnd])(document.querySelector('{LINK}'))")
              == [0, len(address)], "simulated")
        page.keyboard.press("Escape")
        check(f"writeText {what}: Escape hides the field and focuses the button",
              evaluate(page, hidden) and focused(page, COPY) and shows(page, COPIED, ""), "simulated")
        page.locator(COPY).click()
        page.locator(LINK).wait_for()
        page.locator(CLOSE).click()
        check(f"writeText {what}: Close hides the field and focuses the button",
              evaluate(page, hidden) and focused(page, COPY), "simulated")
        env.close()

    page = env.open(LONG)
    play(page)
    run(page, "window.__pauses = 0; audio.addEventListener('pause', () => __pauses++);" + REFUSED)
    page.locator(COPY).click()
    page.locator(LINK).wait_for()
    before = position(page)
    on = until(page, f"!audio.paused && audio.currentTime > {before + 0.5}", 5)
    check("playback goes on while the copy fails", on and evaluate(page, "__pauses") == 0
          and page.locator(LINK).input_value().startswith(ORIGIN + LONG + "#t="), "simulated")
    run(page, TAKEN)
    page.locator(COPY).click()
    check("a later success hides the field", until(page, hidden, 3), "simulated")


def keyboard_and_touch(env):
    page = env.open(LONG)
    allow_clipboard(env, page)
    seek(page, 75)
    page.locator(PLAY).focus()
    for _ in range(10):
        if focused(page, COPY):
            break
        page.keyboard.press("Tab")
    reached = focused(page, COPY)
    page.keyboard.press("Enter")
    check("keyboard only: Tab reaches the button and Enter copies",
          reached and shows(page, COPIED, copied_text(page, 75)) and pasted(env, page) == ORIGIN + LONG + "#t=75")
    env.close()

    mobile = {"is_mobile": True} if env.engine == "chromium" else {}
    page = env.open(LONG, width=375, height=700, has_touch=True, **mobile)
    allow_clipboard(env, page)
    seek(page, 75)
    page.locator(COPY).tap()
    check("touch: a tap copies", shows(page, COPIED, copied_text(page, 75)))
    run(page, REFUSED)
    page.locator(COPY).tap()
    page.locator(LINK).wait_for()
    page.locator(CLOSE).tap()
    check("touch: Close hides the field", until(page, f"document.querySelector('{FIELD}').hidden", 3), "simulated")


def failure_layout(env):
    for path, language in ((LONG, "en"), (RUSSIAN, "ru")):
        def look(page, view):
            if view == "full":
                run(page, REFUSED)
                page.locator(COPY).click()
                page.locator(LINK).wait_for()
            shown = page.locator(LINK).is_visible() and page.locator(CLOSE).is_visible()
            check(f"{language} 320 {view}: the field and Close are visible", shown, "simulated")
            fits(page, f"{language} 320 {view} with the link field", 320)
            accessible(page, f"{language} 320 {view} with the link field")
            run(page, "document.activeElement.blur()")

        both_views(env, path, look, width=320, height=700)

    def contrast(page, view):
        if view == "full":
            run(page, REFUSED)
            page.locator(COPY).click()
            page.locator(LINK).wait_for()
        shows(page, COPIED, strings(page)["uncopied"])
        ratios = evaluate(page, CONTRAST.replace(":is(span, select)", ":is(input, button, [role=status])"))
        weak = [round(ratio, 2) for ratio in ratios if ratio < 4.5]
        check(f"dark, {view}, with the link field: text contrast is at least 4.5 {weak}", ratios and not weak, "simulated")

    both_views(env, LONG, contrast, width=320, color_scheme="dark")
    env.close()

    page = env.open(LONG, width=320, height=380)
    run(page, REFUSED)
    play(page)
    page.locator(COPY).click()
    page.locator(LINK).wait_for()
    reach_end(page)
    page.locator(LINK).focus()
    page.keyboard.press("Escape")
    check("a small compact view without the copy button: Escape in the field moves the focus to Play",
          compact(page) and not page.locator(COPY).is_visible() and focused(page, PLAY), "simulated")


def no_button(env):
    env.server.fault(LONG, "rewrite", lambda body: re.sub(
        rb'<button[^>]*data-podcast-player="?copy\b[^>]*>.*?</button>', b"", body, flags=re.S))
    page = env.open(LONG + "#t=100")
    check("markup without the copy button: the player and links work, no error",
          not page.query_selector(COPY) and paused_at(page, 100) and play(page, 100.2) and not env.errors)
    env.close()

    env.server.fault(LONG, "rewrite", lambda body: re.sub(
        rb'<div class="?podcast-player-link"? hidden>(.*?)</div>', rb"\1", body, flags=re.S))
    page = env.open(LONG)
    bare = evaluate(page, f"document.querySelector('{LINK}').parentElement === document.querySelector('{PANEL}')")
    run(page, TAKEN)
    page.locator(COPY).click()
    hidden = until(page, f"document.querySelector('{LINK}').hidden", 3)
    check("markup with the link field directly in the panel: a copy hides only the field",
          bare and hidden and page.locator(PLAY).is_visible(), "simulated")
    run(page, REFUSED)
    page.locator(COPY).click()
    check("and a failed copy shows it", until(page, f"!document.querySelector('{LINK}').hidden", 3)
          and page.locator(LINK).is_visible(), "simulated")
    env.close()

    env.server.fault(LONG, "rewrite", lambda body: re.sub(rb" data-podcast-saved\b", b"", body))
    page = seeded(env)
    check("markup without the note: the saved position is there all the same, no error",
          paused_at(page, SAVED_AT) and page.locator(NOTE).count() == 0 and play(page, SAVED_AT + 0.2) and not env.errors)


def sharing(env):
    for scenario in (real_copies, shared_positions, link_values, late_success, failed_copies, keyboard_and_touch,
                     failure_layout, no_button):
        scenario(env)
        env.close()


# --- Saved progress -------------------------------------------------------

ARCHIVE = "/radio/@example-show/episodes/"  # a page of the site without the scripts
NAMESAKE = "/radio/field-notes/episodes/long/"  # another show, the same episode ID
PREFIX = "hugo-podcasts/progress/1/"
KEY = PREFIX + "%2Fradio%2F/example-show/long"  # of LONG in each language
CONTINUE = "hugo-podcasts/continue/1"
NOTE = "[data-podcast-saved]"
RESTART = NOTE + " button"
BACK = "[data-podcast-skip='-15']"
SAVED_AT = 4323  # 1:12:03
NOTES = {
    "en": ("You stopped at 1 hour 12 minutes 3 seconds. Press Play to continue.", "Start over"),
    "ru": ("Вы остановились на отметке 1 час 12 минут 3 секунды. Чтобы продолжить, нажмите «Слушать».", "Начать сначала"),
}
# Records the writes to storage from now on, with the time and the position of each.
WRITES = """window.__writes = []; window.__updates = 0; const set = Storage.prototype.setItem;
    audio.addEventListener('timeupdate', () => __updates++);
    Storage.prototype.setItem = function (key, value) {
        __writes.push([key, value, performance.now() / 1000, audio.currentTime]); return set.call(this, key, value); };"""
# Runs before the page scripts: the storage of the browser fails in one way.
FAILING = {
    "no access to localStorage": """Object.defineProperty(window, 'localStorage', {configurable: true,
        get() { throw new DOMException('no', 'SecurityError'); }});""",
    "a full storage": "Storage.prototype.setItem = () => { throw new DOMException('full', 'QuotaExceededError'); };",
    "a failing removal": "Storage.prototype.removeItem = () => { throw new DOMException('no', 'SecurityError'); };",
    "no access to sessionStorage": """Object.defineProperty(window, 'sessionStorage', {configurable: true,
        get() { throw new DOMException('no', 'SecurityError'); }});""",
}
# The connection fails until the recording is loaded again.
FAILURE = """Object.defineProperty(audio, 'error', {configurable: true, get: () => ({code: 2})});
    const load = audio.load;
    audio.load = () => { delete audio.error; delete audio.load; load.call(audio); };
    audio.dispatchEvent(new Event('error'));"""
CORRUPT = ("x", "null", "5", "[]", '{"position":"100"}', '{"position":-5}', '{"position":1e999}', '{"position":null}', '{"other":1}')


def saved(page, key=KEY):
    """The saved position, or None."""
    return evaluate(page, "JSON.parse(localStorage.getItem(arg))?.position ?? null", key)


def entries(page, storage="localStorage"):
    return evaluate(page, f"Object.entries({storage}).sort()")


def store(page, value, key=KEY):
    """Write a record by hand: a position, or any string."""
    value = value if isinstance(value, str) else f'{{"position":{value}}}'
    evaluate(page, "localStorage.setItem(arg[0], arg[1])", [key, value])


def seeded(env, path=LONG, record=SAVED_AT, key=KEY, **options):
    """A page that is opened with a record from before."""
    page = env.open(ARCHIVE, wait=False, **options)
    store(page, record, key)
    env.visit(page, path)
    return page


def listen(page, seconds=0.7):
    """Press Play and hear some of it. Less than about half a second gives no two
    time updates, so nothing counts as heard."""
    before = position(page)
    page.locator(PLAY).click()
    return until(page, f"!audio.paused && !audio.seeking && audio.currentTime > {before + seconds}", 15)


def pause(page):
    page.locator(PLAY).click()
    return until(page, "audio.paused", 5)


def recorded(page, above, below, key=KEY, timeout=5):
    """Whether the saved position comes to lie between the two."""
    return until(page, f"(p => p !== null && p >= {above} && p <= {below})"
                       f"(JSON.parse(localStorage.getItem({key!r}))?.position ?? null)", timeout)


def offered(page, wanted=SAVED_AT, slack=0.5):
    """Paused at the saved position, with the note about it."""
    return (until(page, f"audio.paused && Math.abs(player.position - {wanted}) <= {slack}", 5)
            and page.locator(NOTE).count() == 1)


def at_start(page):
    return (page.locator(NOTE).count() == 0 and evaluate(page, "audio.paused && player.position === 0"))


def note_of(page):
    """The text, the button, and what describes Play."""
    return evaluate(page, """(() => { const note = document.querySelector('[data-podcast-saved]');
        const id = document.querySelector('[data-podcast-player=play]').getAttribute('aria-describedby');
        return [note.querySelector('p').textContent, note.querySelector('button').textContent.trim(),
                id && document.getElementById(id).textContent]; })()""")


def resumed_there(env):
    for path, language in ((LONG, "en"), (RUSSIAN, "ru")):
        page = env.open(path)
        seek(page, SAVED_AT - 0.7)
        started = listen(page) and pause(page)
        left = position(page)
        recorded(page, left - 0.01, left + 0.01)
        env.server.log.clear()
        env.reload(page)
        page.wait_for_timeout(700)
        check(f"{language}: after a pause and a reload, paused at 1:12:03 ({left:.2f})",
              started and offered(page) and abs(position(page) - left) < 0.01 and abs(left - SAVED_AT) < 0.5 and shows(page, ELAPSED, "1:12:03"))
        check(f"{language}: no media request before a user action", not env.server.media())
        text, button = NOTES[language]
        check(f"{language}: the note names the time in words and offers to start over, and describes Play {note_of(page)}",
              note_of(page) == [text, button, text])
        check(f"{language}: Play continues there, and the note and the description go away",
              listen(page) and left < position(page) < left + 5 and page.locator(NOTE).count() == 0
              and page.locator(PLAY).get_attribute("aria-describedby") is None)
        env.close()


def periodic_saves(env):
    page = env.open(LONG)
    run(page, WRITES)
    play(page, 0)
    until(page, f"__writes.filter(w => w[0] === {KEY!r}).length >= 3", 20)
    writes = evaluate(page, "__writes.filter(w => w[0] === arg)", KEY)
    updates = evaluate(page, "__updates")
    gaps = [round(b[2] - a[2], 1) for a, b in zip(writes, writes[1:])]
    check(f"while playing, saved about every 5 s: {len(writes)} writes for {updates} time updates, gaps {gaps}",
          len(writes) == 3 and updates > 20 and all(4.9 <= gap < 6 for gap in gaps))
    pause(page)
    there = position(page)
    check("a pause saves the exact position", recorded(page, there - 0.01, there + 0.01))
    for what, key, wanted in (("forward", "ArrowRight", there + 5), ("back", "ArrowLeft", there)):
        page.locator(SEEK).focus()
        page.keyboard.press(key)
        check(f"a committed keyboard seek {what} in a session is saved while paused",
              recorded(page, wanted - 0.01, wanted + 0.01) and evaluate(page, "audio.paused"))
    r = box(page, SEEK)
    page.mouse.click(r["x"] + r["width"] * 0.5, r["y"] + r["height"] / 2)
    check("a committed slider seek in a session is saved while paused",
          recorded(page, 7000, 7500) and abs(saved(page) - position(page)) < 0.01)
    before = position(page)
    page.locator(BACK).click()
    back = recorded(page, before - 15.01, before - 14.99)
    env.reload(page)
    check("a rewind by 15 s is saved and survives a reload", back and offered(page, before - 15, 0.01))
    env.close()


def leaving(env):
    for what, leave in (("a reload", env.reload), ("another page", lambda page: env.visit(page, PILOT))):
        page = env.open(LONG)
        seek(page, 600)
        listen(page)
        recorded(page, 600, 610)
        first = saved(page)
        until(page, "audio.currentTime > 603", 10)  # before the next periodic save
        periodic, before = saved(page), position(page)
        leave(page)
        got = saved(page)
        check(f"left while playing by {what}: the position of that moment is saved, not the last periodic one "
              f"({first:.1f}, {periodic:.1f}, {before:.2f} -> {got:.2f})",
              periodic < 601 and before - 0.01 <= got < before + 1.5)
        env.close()


def start_over(env):
    server = env.server
    page = seeded(env)
    page.locator(RESTART).focus()
    page.keyboard.press("Enter")
    removed = saved(page)
    check("Start over: plays from the start, removes the note and moves the focus to Play",
          until(page, "!audio.paused && audio.currentTime > 0.3 && audio.currentTime < 5", 15)
          and page.locator(NOTE).count() == 0 and focused(page, PLAY))
    until(page, "audio.currentTime > 1", 5)
    check(f"Start over: the old record is removed at once ({removed})", removed is None or removed < 5)
    env.reload(page)
    page.wait_for_timeout(500)
    check(f"Start over survives a reload (position {position(page):.2f})", position(page) < 8 and (saved(page) or 0) < 8
          and (page.locator(NOTE).count() == 0 or saved(page) is not None))
    env.close()

    server.fault(".mp3", "stall")  # so that nothing is heard before the reload
    page = seeded(env)
    page.locator(RESTART).click()
    gone = saved(page) is None and page.locator(NOTE).count() == 0
    env.reload(page)
    page.wait_for_timeout(500)
    check("Start over before anything is heard: the record stays removed, a reload starts at 0 without a note",
          gone and at_start(page) and entries(page) == [])


def completion(env):
    page = env.open(PILOT)
    play(page, 0.6)
    ended = until(page, "audio.ended", 20)
    check("short recording played to the real end: no record stays",
          ended and until(page, "Object.keys(localStorage).length === 0", 3))
    run(page, "dispatchEvent(new PageTransitionEvent('pagehide', {persisted: false})); audio.dispatchEvent(new Event('pause'));"
              " document.dispatchEvent(new Event('visibilitychange'))")
    check("late pagehide and pause events after the end do not bring it back", entries(page) == [], "simulated")
    env.reload(page)
    page.wait_for_timeout(500)
    check("after the end, a reload starts at 0 without a note, and leaves no record",
          at_start(page) and entries(page) == [] and entries(page, "sessionStorage") == [])
    env.close()

    # Less is left after the pause than it takes to count as listening again.
    page = env.open(PILOT)
    names = evaluate(page, "(a => [a.dataset.podcastEpisodeShow, a.dataset.podcastEpisodePage])"
                           "(document.querySelector('[data-podcast-episode-page]'))")
    key = PREFIX + "%2Fshow%2F/" + "/".join(quote(name, safe="") for name in names)
    play(page, 0.6)
    pause(page)
    kept, left = saved(page, key), evaluate(page, "audio.duration - audio.currentTime")
    page.locator(PLAY).click()
    ended = until(page, "audio.ended", 20)
    removed = until(page, "Object.keys(localStorage).length === 0", 3)
    check(f"paused {left:.2f} s before the end, resumed and finished: the record is removed (saved {kept}, then {saved(page, key)})",
          kept is not None and ended and removed)
    env.close()

    page = seeded(env, PILOT, record=1.001, key=key)
    noted = page.locator(NOTE).count() == 1
    page.locator(PLAY).click()
    ended = until(page, "audio.ended", 20)
    check("offered just before the end and finished: the note goes away with the record",
          noted and ended and until(page, f"localStorage.getItem({key!r}) === null", 3) and page.locator(NOTE).count() == 0)
    env.close()

    page = env.open(LONG)
    seek(page, 14496)
    listen(page)
    kept = recorded(page, 14496, 14500)
    ended = until(page, "audio.ended", 15)
    duration = evaluate(page, "audio.duration")
    if env.engine == "chromium" or ended:
        check("long recording near its end: completion removes the record",
              kept and ended and until(page, "Object.keys(localStorage).length === 0", 3))
        replay = shows(page, PLAY + " span", strings(page)["replay"])
        env.reload(page)
        page.wait_for_timeout(500)
        check("long recording: a reload after the end starts at 0 without a note",
              replay and at_start(page) and saved(page) is None)
        env.visit(page, LONG + "#t=100")
        check("long recording: a link to a time works after completion", paused_at(page, 100))
        seek(page, 14497)
        listen(page)
        until(page, "audio.ended", 15)
        page.locator(PLAY).click()
        check("long recording: replay works after completion, and is saved again",
              until(page, "!audio.paused && audio.currentTime > 0.3 && audio.currentTime < 5", 5)
              and recorded(page, 0, 5))
    else:
        # Firefox only estimates the length of this file and may not report an end.
        print(f"note {env.engine}: no end of the long recording, duration {duration}, position {position(page)}, "
              f"saved {saved(page)}", flush=True)
    env.close()

    page = env.open(LONG)
    seek(page, 14495)
    play(page, 14498)
    pause(page)
    there = position(page)
    recorded(page, there - 0.01, there + 0.01)
    env.reload(page)
    check(f"a deliberate pause 2 s before the end is kept ({there:.2f})", 14497.9 < there and offered(page, there, 0.01))
    page.locator(PLAY).click()
    check("and Play goes on from there",
          until(page, f"!audio.paused && !audio.seeking && audio.currentTime > {there + 0.3}", 15))


def linked_times(env):
    for fragment, seconds, shown in (("#t=1240.5", 1240.5, "0:20:40"), ("#t=0", 0, "0:00:00")):
        page = seeded(env, LONG + fragment)
        page.wait_for_timeout(500)
        check(f"{fragment} over a saved 1:12:03: paused at the link, no note",
              paused_at(page, seconds) and shows(page, ELAPSED, shown) and page.locator(NOTE).count() == 0)
        run(page, TAKEN)
        page.locator(COPY).click()
        env.reload(page)
        opened = paused_at(page, seconds)
        env.visit(page, PILOT)
        check(f"{fragment}: opening, copying, reloading and leaving keep the old record", opened and saved(page) == SAVED_AT)
        env.visit(page, LONG)
        check(f"{fragment}: a visit without the fragment then offers 1:12:03", offered(page, slack=0.01))
        env.visit(page, ARCHIVE, wait=False)
        env.visit(page, LONG + fragment)
        heard = listen(page, 1)
        there = position(page)
        check(f"{fragment}: after listening from the link, the new position is saved ({saved(page):.2f})",
              heard and recorded(page, max(seconds, 0.01), there + 1))
        pause(page)
        there = position(page)
        recorded(page, there - 0.01, there + 0.01)
        env.visit(page, ARCHIVE, wait=False)
        env.visit(page, LONG)
        check(f"{fragment}: and it is what the next visit offers" + (" (from 1 s on)" if seconds == 0 else ""),
              offered(page, there, 0.01))
        env.close()

    page = seeded(env, LONG + "#t=abc")
    check("an invalid fragment: the saved position is offered", offered(page, slack=0.01))


def beyond_the_end(env):
    page = seeded(env, LONG + "#t=99999")
    accepted = paused_at(page, 99999)
    page.locator(PLAY).click()
    until(page, "audio.currentTime > 14499", 15)
    page.wait_for_timeout(3000)
    got = saved(page)
    state = evaluate(page, "[audio.currentTime, audio.duration, audio.ended]")
    # The first estimate of the length is a little short in Chromium and long in
    # Firefox, so a moment plays there. That is not listening.
    check(f"#t=99999 then Play: the existing record survives (saved {got}; position, duration, ended {state})",
          accepted and got == SAVED_AT)
    env.reload(page)
    page.wait_for_timeout(500)
    check(f"#t=99999 then Play and a reload: the record is still there (saved {saved(page)})", saved(page) == SAVED_AT)
    env.close()

    key = PREFIX + "%2Fshow%2F/local-show/pilot"
    page = seeded(env, PILOT + "#t=0.8", record=0.5, key=key)
    before = saved(page, key)
    page.locator(PLAY).click()
    check("a link to the last moment, played to the end: completed, the record is removed",
          before == 0.5 and until(page, "audio.ended", 15) and until(page, f"localStorage.getItem({key!r}) === null", 3))
    env.close()

    page = seeded(env, record=20000)
    page.locator(PLAY).click()
    # Until the metadata is there, the element still holds the saved position.
    started = until(page, "!audio.paused && !audio.seeking && audio.readyState > 2 && audio.currentTime > 0.5", 15)
    check(f"a saved position beyond the real end: playback starts at 0, not at the end (at {position(page):.2f})",
          started and position(page) < 5 and page.locator(NOTE).count() == 0)
    check(f"and the stale record gives way to what is heard (saved {saved(page)})", recorded(page, 0, 6))


def native_beyond_the_end(env):
    """The browser's control moves the element without telling the player."""
    server = env.server
    key = PREFIX + "%2Fshow%2F/local-show/pilot"
    for what in ("player.js missing", "native control wanted by the theme"):
        for path, name, back in ((LONG, KEY, 14440), (PILOT, key, 0.2)):
            page = env.open(ARCHIVE, wait=False)
            store(page, 7, name)
            if what == "player.js missing":
                server.fault("/podcasts/player.", "404", suffix=".js")
                env.expect_errors = True
            else:
                server.css = ":root { --podcast-player: none }"
            env.visit(page, path + "#t=99999", wait=False)
            run(page, "audio.play()")
            until(page, "audio.readyState > 0 && !audio.seeking && audio.currentTime < 99999 && audio.currentTime > 0.5", 15)
            page.wait_for_timeout(1000)
            kept = saved(page, name)
            run(page, f"audio.pause(); audio.currentTime = {back}")
            until(page, "!audio.seeking", 10)
            run(page, "audio.play()")
            if path == LONG:
                check(f"{what}, #t=99999, then a move into the last two minutes: it is saved (saved {kept}, then {saved(page, name)})",
                      kept == 7 and recorded(page, back, back + 20, name, 10))
            else:
                ended = until(page, "audio.ended", 15)
                check(f"{what}, #t=99999, then a short recording to its end: the record is removed (saved {kept}, then {saved(page, name)})",
                      kept == 7 and ended and until(page, f"localStorage.getItem({name!r}) === null", 3))
            env.close()

    page = env.open(ARCHIVE, wait=False)
    store(page, SAVED_AT)
    server.fault("/podcasts/player.", "404", suffix=".js")
    env.expect_errors = True
    server.fault(".mp3", "noranges")
    server.fault(".mp3", "trickle", 40_000)
    env.visit(page, LONG + "#t=99999", wait=False)
    run(page, "audio.play()")
    playing = until(page, "audio.played.length > 0 && audio.played.end(0) - audio.played.start(0) > 1 && audio.currentTime < 100", 20)
    check(f"no byte ranges, without the player, #t=99999: the record survives (saved {saved(page)})",
          playing and saved(page) == SAVED_AT)


def no_ranges(env):
    env.server.fault(".mp3", "noranges")
    env.server.fault(".mp3", "trickle", 40_000)  # so that not all of it is there
    page = seeded(env)
    page.locator(PLAY).click()
    said = shows(page, STATUS, strings(page)["unseekable"], 15)
    playing = until(page, "!audio.paused && audio.currentTime > 3", 20)
    check(f"no byte ranges: the saved position is refused, and playback starts at the beginning (at {position(page):.1f})",
          said and playing and position(page) < 15 and page.locator(NOTE).count() == 0)
    check(f"no byte ranges: the record survives that (saved {saved(page)})", saved(page) == SAVED_AT)
    pause(page)
    env.reload(page)
    check(f"no byte ranges: it survives a pause and a reload (saved {saved(page)})", saved(page) == SAVED_AT)
    # Again, then a position that can be reached.
    page.locator(PLAY).click()
    shows(page, STATUS, strings(page)["unseekable"], 15)
    until(page, "!audio.paused && audio.currentTime > 3", 20)
    kept = saved(page) == SAVED_AT
    moved = seek(page, 1)
    if moved or env.engine != "chromium":
        check(f"no byte ranges: a later deliberate seek saves again (seek {moved}, saved {saved(page)})",
              kept and moved and recorded(page, 1, 15))
    else:  # without byte ranges Chromium cannot seek at all
        run(page, "player.dispatchEvent(new CustomEvent('podcast-seek', {detail: {position: 1, refused: false}}))")
        check(f"no byte ranges: after a later deliberate seek it saves again (saved {saved(page)})",
              kept and recorded(page, 1, 100, timeout=8), "simulated")
    env.close()

    def refusing(record=SAVED_AT):
        env.server.fault(".mp3", "noranges")
        env.server.fault(".mp3", "trickle", 40_000)
        return seeded(env, record=record)

    page = refusing()
    page.locator(PLAY).click()
    shows(page, STATUS, strings(page)["unseekable"], 15)
    until(page, "!audio.paused && audio.currentTime > 3", 20)
    env.server.faults.clear()
    run(page, FAILURE)
    failed = shows(page, PLAY + " span", strings(page)["retry"])
    there = position(page)
    again = listen(page, 1)
    pause(page)
    check(f"no byte ranges, a failure and Try again at {there:.1f}: the record survives (saved {saved(page)})",
          failed and again and position(page) < there + 10 and saved(page) == SAVED_AT, "simulated")
    env.close()

    page = refusing()
    page.locator(PLAY).click()
    shows(page, STATUS, strings(page)["unseekable"], 15)
    until(page, "!audio.paused && audio.currentTime > 3", 20)
    run(page, "window.__refused = 0; player.addEventListener('podcast-seek', (e) => { __refused += e.detail.refused; });"
              "location.hash = '#t=9000'")
    refused_again = until(page, "__refused === 1", 10)
    there = position(page)
    until(page, f"audio.currentTime > {there + 6}", 20)
    check(f"no byte ranges, then a link that is refused too (at {there:.1f}): the record survives (saved {saved(page)})",
          refused_again and there < 100 and saved(page) == SAVED_AT)
    env.close()

    page = refusing(record=30)
    page.locator(PLAY).click()
    said = shows(page, STATUS, strings(page)["unseekable"], 15)
    run(page, "audio.playbackRate = 8")
    passed = recorded(page, 30.01, 200, timeout=20)
    run(page, "audio.playbackRate = 1; audio.currentTime = 5")  # Chromium goes to 0
    check(f"no byte ranges: once the old position is passed, going back is saved (saved {saved(page)})",
          said and passed and recorded(page, 0, 20, timeout=8))
    env.close()

    if env.engine == "firefox":  # Chromium cannot seek here
        page = refusing()
        page.locator(PLAY).click()
        shows(page, STATUS, strings(page)["unseekable"], 15)
        until(page, "!audio.paused && audio.currentTime > 4", 20)
        kept = saved(page) == SAVED_AT
        run(page, "audio.currentTime = 2")
        check(f"no byte ranges: a position that another script chooses is saved (saved {saved(page)})",
              kept and recorded(page, 1.9, 15))
        env.close()

    env.server.fault("/podcasts/player.", "404", suffix=".js")
    page = env.open(ARCHIVE, wait=False)
    store(page, SAVED_AT)
    env.server.fault(".mp3", "noranges")
    env.server.fault(".mp3", "trickle", 40_000)
    env.visit(page, LONG, wait=False)
    run(page, "audio.play()")
    playing = until(page, "audio.played.length > 0 && audio.played.end(0) - audio.played.start(0) > 1 && audio.currentTime < 100", 20)
    check(f"no byte ranges, without the player: the record survives (saved {saved(page)})",
          playing and saved(page) == SAVED_AT)


def unfinished(env):
    server = env.server
    page = seeded(env)
    r = box(page, SEEK)
    y = r["y"] + r["height"] / 2

    def cancelled_drag():
        page.mouse.move(r["x"] + r["width"] * 0.3, y)
        page.mouse.down()
        page.mouse.move(r["x"] + r["width"] * 0.7, y, steps=5)
        page.keyboard.press("Escape")
        page.mouse.up()
        page.wait_for_timeout(300)

    cancelled_drag()
    env.reload(page)
    check("a cancelled drag on the offer leaves the record", offered(page, slack=0.01) and saved(page) == SAVED_AT)
    seek(page, 900)
    env.reload(page)
    check("a seek without listening leaves the record", offered(page, slack=0.01) and saved(page) == SAVED_AT)
    r = box(page, SEEK)
    y = r["y"] + r["height"] / 2
    listen(page)
    pause(page)
    there = position(page)
    recorded(page, there - 0.01, there + 0.01)
    cancelled_drag()
    check(f"a cancelled drag in a session leaves the last position ({there:.2f})",
          abs(saved(page) - there) < 0.01 and abs(position(page) - there) < 0.01)
    env.close()

    server.fault(".mp3", "404")
    page = seeded(env)
    page.locator(PLAY).click()
    failed = shows(page, PLAY + " span", strings(page)["retry"], 10)
    env.reload(page)
    check("a missing file: the record is unchanged after the failure and a reload",
          failed and saved(page) == SAVED_AT and offered(page, slack=0.01))
    page.locator(PLAY).click()
    shows(page, PLAY + " span", strings(page)["retry"], 10)
    server.faults.clear()
    page.locator(PLAY).click()
    again = until(page, f"!audio.paused && audio.currentTime > {SAVED_AT + 0.5}", 15)
    check("repaired: Try again plays at the saved position and saves from there",
          again and position(page) < SAVED_AT + 10 and recorded(page, SAVED_AT, SAVED_AT + 10))
    env.close()

    server.fault(".mp3", "stall")
    page = seeded(env)
    page.locator(PLAY).click()
    page.wait_for_timeout(1500)
    waited = evaluate(page, "!audio.paused && audio.readyState === 0") and saved(page) == SAVED_AT
    env.reload(page)
    check("stalled loading, then a reload: the record is unchanged", waited and saved(page) == SAVED_AT)
    env.close()

    server.fault(".mp3", "trickle", 40_000)
    page = env.open(LONG)
    seek(page, 100)
    listen(page)
    pause(page)
    there = position(page)
    recorded(page, there - 0.01, there + 0.01)
    server.fault(".mp3", "stall")  # from the next request on
    page.locator(PLAY).click()
    moved = seek(page, 12000)
    page.wait_for_timeout(1000)
    unresolved = evaluate(page, "audio.seeking")
    before = saved(page)
    env.visit(page, PILOT)
    got = saved(page)
    check(f"leaving during an unresolved seek keeps the last confirmed position ({there:.2f}, {before}, {got})",
          moved and unresolved and there - 0.01 <= got < there + 3 and before == got)


def refused_start(env):
    """Playing at 3 s, because the server allowed no jump to the saved position.
    Returns the page, and whether the record has survived that."""
    page = simulated_media(env)
    store(page, SAVED_AT)
    run(page, """
        const m = testMedia;
        Object.assign(m, {time: 0, ready: 0, duration: NaN, ranges: []});
        location.hash = '#t=4323';
    """)
    pending = until(page, "player.position === 4323 && !player.settled", 3)
    run(page, """
        const m = testMedia;
        Object.assign(m, {time: 0, ready: 4, duration: 14500, ranges: [[0, 10]]});
        m.emit('loadedmetadata', 'canplay');
        m.paused = false;
        m.emit('play', 'playing');
        m.time = 2.75; m.emit('timeupdate');
        m.time = 3; m.emit('timeupdate');
    """)
    return page, pending and saved(page) == SAVED_AT and evaluate(page, "player.settled && player.position === 3")


def protected_moves(env):
    """The server could only play the start. A second choice may also fail."""
    for case, wanted in (("interrupted", SAVED_AT), ("refused later", SAVED_AT),
                         ("short rewind", 2.5), ("finished seek", 8)):
        page, kept = refused_start(env)
        if case == "refused later":
            run(page, "Object.assign(testMedia, {ready: 1, ranges: []}); testMedia.emit('waiting')")
            accepted = seek(page, 9000) and evaluate(page, "!player.settled")
            run(page, """
                Object.assign(testMedia, {ready: 4, ranges: [[0, 10]]});
                testMedia.emit('progress', 'canplay');
            """)
            accepted = accepted and evaluate(page, "player.settled && player.position === 3")
        else:
            accepted = seek(page, 2.5 if case == "short rewind" else 8)
            run(page, "testMedia.seeking = true; testMedia.emit('seeking')")
            if case != "interrupted":
                run(page, "testMedia.seeking = false; testMedia.emit('seeked')")
        run(page, "testMedia.paused = true; testMedia.emit('pause'); dispatchEvent(new PageTransitionEvent('pagehide'))")
        check(f"after a refused start, {case} should leave {wanted} (saved {saved(page)})",
              kept and accepted and saved(page) == wanted, "simulated")
        env.close()


def protected_retries(env):
    """Try again asks for the same position once more. That is not a choice, and
    a choice that was still on its way stays one."""
    for case, choice, wanted in (("Try again", None, SAVED_AT), ("a short rewind, a failure, Try again", 2.5, 2.75),
                                 ("the start, a failure, Try again", 0, 0.25),
                                 ("a rewind, a failure, Try again, refused", 2.5, SAVED_AT)):
        page, kept = refused_start(env)
        run(page, """
            const m = testMedia;
            m.error = null;
            Object.defineProperty(audio, 'error', {get: () => m.error});
            audio.pause = () => { m.paused = true; m.emit('pause'); };
            audio.load = () => { Object.assign(m, {error: null, ready: 0, time: 0, seeking: false, ranges: []}); m.emit('emptied', 'loadstart'); };
            audio.play = () => { m.paused = false; m.emit('play', 'waiting'); return Promise.resolve(); };
            window.__retries = [];
            player.addEventListener('podcast-seek', (e) => __retries.push(e.detail.retry));
        """)
        if choice is not None:
            kept = seek(page, choice) and kept
            run(page, "testMedia.seeking = true; testMedia.emit('seeking')")
        run(page, "testMedia.error = {code: 2}; testMedia.emit('error')")
        failed = shows(page, PLAY + " span", strings(page)["retry"]) and saved(page) == SAVED_AT
        page.locator(PLAY).click()
        there = 3 if choice is None else choice
        again = position(page) == there and evaluate(page, "!player.settled")
        if case.endswith("refused"):
            run(page, "Object.assign(testMedia, {ready: 4, time: 0}); testMedia.emit('loadedmetadata', 'canplay', 'playing', 'timeupdate')")
        else:
            run(page, "Object.assign(testMedia, {ready: 4, ranges: [[0, 10]]}); testMedia.emit('loadedmetadata')")
            if there > 0:  # the browser goes to the start without an event
                run(page, "testMedia.emit('seeking', 'seeked')")
            run(page, "testMedia.emit('canplay', 'playing', 'timeupdate')")
        run(page, "testMedia.time += 0.25; testMedia.emit('timeupdate'); audio.pause(); dispatchEvent(new PageTransitionEvent('pagehide'))")
        got, flags = saved(page), evaluate(page, "__retries")
        check(f"after a refused start, {case}: {wanted} is saved (saved {got}, retry {flags})",
              kept and failed and again and got == wanted and flags[:2] == ([True] if choice is None else [False, True]), "simulated")
        env.close()

    page, kept = refused_start(env)
    first = seek(page, 2)
    run(page, "testMedia.seeking = true; testMedia.emit('seeking')")
    second = seek(page, 32)
    run(page, "testMedia.seeking = false; testMedia.emit('seeked')")
    check(f"after a refused start, a short rewind counts although the next move is refused meanwhile (saved {saved(page)})",
          kept and first and not second and saved(page) == 2, "simulated")
    env.close()

    # The element says that it can go there, and lands at the start.
    page, kept = refused_start(env)
    seek(page, 8)
    run(page, "testMedia.time = 0; testMedia.emit('seeking', 'seeked', 'timeupdate'); testMedia.time = 0.5; testMedia.emit('timeupdate', 'pause')")
    check(f"after a refused start, a choice that lands at the start instead: the record survives (saved {saved(page)})",
          kept and saved(page) == SAVED_AT, "simulated")
    env.close()


def evidence(env):
    """What counts as a playback that a reload interrupts."""
    page = simulated_media(env)
    hide = "dispatchEvent(new PageTransitionEvent('pagehide'))"

    def left():
        run(page, hide)
        got = evaluate(page, f"sessionStorage.getItem({CONTINUE!r}) !== null")
        run(page, f"sessionStorage.removeItem({CONTINUE!r})")
        return got

    run(page, "testMedia.paused = false; testMedia.emit('play', 'playing', 'timeupdate'); testMedia.time = 11; testMedia.emit('timeupdate')")
    playing = left()
    run(page, "testMedia.ready = 2; testMedia.emit('waiting')")
    check("playing, and waiting for more data without a pause, are evidence", playing and left(), "simulated")
    # load() stops the playback without the event "pause".
    run(page, "testMedia.ready = 0; testMedia.emit('emptied'); testMedia.ready = 2; testMedia.emit('play', 'waiting')")
    check("a request to play after load() is none", not left(), "simulated")
    run(page, "testMedia.ready = 4; testMedia.emit('playing', 'timeupdate')")
    started = left()
    run(page, "testMedia.time = 11.3; testMedia.emit('timeupdate')")
    check("it is again once something is heard", not started and left(), "simulated")


def pending_after_pause(env):
    page = simulated_media(env)
    page.context.add_init_script(COUNTED)
    run(page, """
        const m = testMedia;
        m.paused = false; m.emit('play', 'playing', 'timeupdate');
        m.time = 11; m.emit('timeupdate');
        m.paused = true; m.emit('pause');
        // A new play request is still waiting for data. Nothing has played since the pause.
        m.ready = 2; m.paused = false; m.emit('play', 'waiting');
    """)
    before = saved(page)
    env.reload(page)
    check("a pending request after a pause cannot authorize sound on reload",
          before == 11 and evaluate(page, "window.__plays === 0 && audio.paused && player.position === 11"),
          "simulated")


def bad_continuation(env):
    page = env.open(ARCHIVE, wait=False)
    store(page, SAVED_AT)
    run(page, f"sessionStorage.setItem({CONTINUE!r}, JSON.stringify({{key: {KEY!r}, at: {{toString: null}}}}))")
    env.visit(page, LONG + "#t=1240.5")
    check("an invalid continuation time cannot break a direct link",
          paused_at(page, 1240.5) and saved(page) == SAVED_AT and not env.errors, "simulated")
    env.close()

    page = seeded(env, init=REFUSING + FAILING["a failing removal"])
    run(page, f"sessionStorage.setItem({CONTINUE!r}, JSON.stringify({{key: {KEY!r}, at: Date.now()}}))")
    env.reload(page)
    paused = evaluate(page, "audio.paused && window.__plays <= 1")
    env.reload(page)
    check("a continuation record whose removal failed cannot cause repeated play attempts",
          paused and evaluate(page, "window.__plays === 0 && audio.paused && player.position === 4323"),
          "simulated")
    env.close()

    page = seeded(env, init=REFUSING + "Storage.prototype.removeItem = () => {};")
    run(page, f"sessionStorage.setItem({CONTINUE!r}, JSON.stringify({{key: {KEY!r}, at: Date.now()}}))")
    env.reload(page)
    check("nor can one that stays although its removal reports nothing",
          evaluate(page, "window.__plays === 0 && audio.paused && player.position === 4323"), "simulated")


def paused_before_script(env):
    pending = env.server.fault("/podcasts/position.", "stall", suffix=".js")
    try:
        page = env.open(LONG, wait=False, goto="commit")
        page.wait_for_selector(PANEL, state="attached")
        heard = play(page, 1.5) and pause(page)
        stopped = position(page)
        before = evaluate(page, "audio.played.length > 0 && !audio.hasAttribute('data-podcast-position')")
    finally:
        pending["release"].set()
    loaded = until(page, "audio.hasAttribute('data-podcast-position')")
    env.visit(page, ARCHIVE, wait=False)
    got = saved(page)
    check(f"listened and paused before the script arrived, then left at {stopped:.2f} (saved {got})",
          heard and before and loaded and got is not None and abs(stopped - got) < 0.1)


def before_script(env):
    """What the script finds when it arrives late."""
    for case, wanted in (("an earlier position", "kept"), ("a move after the start", "moved"), ("a move under way", "kept"),
                         ("a move that ends later", "moved"), ("the end", "removed")):
        path, key = (PILOT, PREFIX + "%2Fshow%2F/local-show/pilot") if case == "the end" else (LONG, KEY)
        page = env.open(ARCHIVE, wait=False)
        store(page, 5000, key)
        pending = env.server.fault("/podcasts/position.", "stall", suffix=".js")
        try:
            env.visit(page, path, wait=False, goto="commit")
            page.wait_for_selector(PANEL, state="attached")
            if case == "the end":
                page.locator(PLAY).click()
                ready = until(page, "audio.ended", 20)
            else:
                ready = play(page, 1.5) and pause(page)
            if "move" in case:
                ready = seek(page, 600) and until(page, "!audio.seeking", 10) and ready
            if case in ("a move under way", "a move that ends later"):
                run(page, "Object.defineProperty(audio, 'seeking', {configurable: true, get: () => true})")
            ready = ready and evaluate(page, "!audio.hasAttribute('data-podcast-position')")
        finally:
            pending["release"].set()
        ready = until(page, "audio.hasAttribute('data-podcast-position')") and ready
        if case == "a move that ends later":
            ready = ready and saved(page, key) == 5000
            run(page, "delete audio.seeking; audio.dispatchEvent(new Event('seeked'))")
        env.visit(page, ARCHIVE, wait=False)
        got = saved(page, key)
        check(f"played before the script arrived, {case}: the earlier position is {wanted} (saved {got})",
              ready and got == {"kept": 5000, "moved": 600, "removed": None}[wanted],
              "simulated" if "way" in case or "later" in case else "real")
        env.close()


def failed_before_script(env):
    for again in (False, True):  # whether Try again is waiting for data when the script arrives
        page = env.open(ARCHIVE, wait=False)
        store(page, SAVED_AT)
        env.server.fault(".mp3", "404")
        pending = env.server.fault("/podcasts/position.", "stall", suffix=".js")
        try:
            env.visit(page, LONG, wait=False, goto="commit")
            page.wait_for_selector(PANEL, state="attached")
            page.locator(PLAY).click()
            failed = shows(page, PLAY + " span", strings(page)["retry"], 10)
            env.server.faults[:] = [f for f in env.server.faults if f is pending]
            if again:
                env.server.fault(".mp3", "delay", 3)
                page.locator(PLAY).click()
                failed = evaluate(page, "!audio.paused && audio.readyState === 0") and failed
            failed = failed and evaluate(page, "audio.played.length === 0 && !audio.hasAttribute('data-podcast-position')")
        finally:
            pending["release"].set()
        failed = until(page, "audio.hasAttribute('data-podcast-position')") and failed
        heard = until(page, "audio.currentTime > 1", 15) if again else listen(page, 1)
        pause(page)
        check(f"a failure before the script arrived and before anything was heard, Try again {'before' if again else 'after'} it: "
              f"the record survives (saved {saved(page)})", failed and heard and position(page) < 30 and saved(page) == SAVED_AT)
        env.close()


def progress(env):
    for scenario in (resumed_there, periodic_saves, leaving, start_over, linked_times,
                     protected_moves, protected_retries, evidence, pending_after_pause, bad_continuation,
                     paused_before_script, before_script, failed_before_script):
        scenario(env)
        env.close()


def finishing(env):
    for scenario in (completion, beyond_the_end, native_beyond_the_end, no_ranges, unfinished):
        scenario(env)
        env.close()


# --- Identity and storage -------------------------------------------------

def same_and_other(env):
    page = seeded(env, RUSSIAN)
    check("the Russian page finds the record of the English one", offered(page, slack=0.01))
    env.visit(page, LONG + "index.html?from=elsewhere")
    check("the same page at another address finds it", offered(page, slack=0.01))
    for what, path in (("another episode of the show", "/radio/@example-show/episodes/getting-started/"),
                       ("another show with the same episode ID", NAMESAKE)):
        env.visit(page, path)
        page.wait_for_timeout(300)
        check(f"{what} does not", at_start(page) and saved(page) == SAVED_AT)
    ids = evaluate(page, "(a => [a.dataset.podcastEpisodeShow, a.dataset.podcastEpisodePage])"
                         "(document.querySelector('[data-podcast-episode-page]'))")
    seek(page, 0)
    listen(page, 0.6)
    own = PREFIX + "%2Fradio%2F/field-notes/long"
    check(f"that show, with the IDs {ids}, has a record of its own",
          ids == ["field-notes", "long"] and recorded(page, 0, 5, own) and saved(page) == SAVED_AT)
    env.close()


def two_sites(env):
    # The record that the same show and episode would have on the other site.
    page = seeded(env, key=PREFIX + "%2Fshow%2F/example-show/long")
    page.wait_for_timeout(300)
    check("a record of the site under /show/ is not used under /radio/", at_start(page), "simulated")
    listen(page)
    pause(page)
    env.visit(page, PILOT)
    page.wait_for_timeout(300)
    empty = at_start(page)
    play(page, 0.6)
    pause(page)
    keys = [key for key, _ in entries(page)]
    sites = sorted({key.removeprefix(PREFIX).split("/")[0] for key in keys})
    check(f"the sites under /show/ and /radio/ keep separate records {keys}",
          empty and len(keys) == 3 and sites == ["%2Fradio%2F", "%2Fshow%2F"])
    env.close()


def without_identity(env):
    for what, attribute in (("the show ID", "data-podcast-episode-show"), ("the site", "data-podcast-site")):
        env.server.fault(LONG, "rewrite", functools.partial(
            lambda name, body: re.sub(rb" " + name + rb'(="[^"]*"|=[^\s>]*)?', b"", body), attribute.encode()))
        page = seeded(env, LONG)
        page.wait_for_timeout(300)
        gone = evaluate(page, f"!document.querySelector('[{attribute}]')")
        empty = at_start(page)
        listen(page)
        pause(page)
        env.reload(page)
        check(f"without {what}: nothing is read or stored",
              gone and empty and at_start(page) and entries(page) == [[KEY, '{"position":%d}' % SAVED_AT]]
              and entries(page, "sessionStorage") == [], "simulated")
        env.visit(page, ARCHIVE, wait=False)
        env.visit(page, LONG + "#t=100")
        run(page, TAKEN)
        page.locator(COPY).click()
        check(f"without {what}: links are followed and copied",
              paused_at(page, 100) and evaluate(page, "__copies.map(c => c.text)") == [ORIGIN + LONG + "#t=100"]
              and play(page, 100.2), "simulated")
        env.close()


def two_tabs(env):
    first = seeded(env)
    second = env.tab(first.context)
    env.visit(second, LONG)
    seek(second, 5000)
    listen(second)
    pause(second)
    newer = position(second)
    recorded(second, newer - 0.01, newer + 0.01)
    first.bring_to_front()
    first.wait_for_timeout(300)
    check("when the other tab saves, an idle one neither moves nor starts",
          offered(first, slack=0.01) and shows(first, ELAPSED, "1:12:03"))
    run(first, "Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => 'hidden'});"
               " document.dispatchEvent(new Event('visibilitychange'))")
    check("hiding an idle tab does not undo the newer record", abs(saved(second) - newer) < 0.01, "simulated")
    env.visit(first, ARCHIVE, wait=False)
    first.close(run_before_unload=True)
    second.wait_for_timeout(300)
    check(f"leaving and closing an idle tab does not either ({saved(second)})", abs(saved(second) - newer) < 0.01)
    env.close()

    # The idle tab has listened before, so it has a position of its own.
    first = env.open(LONG)
    seek(first, 300)
    listen(first)
    pause(first)
    recorded(first, 300, 310)
    second = env.tab(first.context)
    env.visit(second, LONG)
    seek(second, 5000)
    listen(second)
    pause(second)
    newer = position(second)
    recorded(second, newer - 0.01, newer + 0.01)
    run(first, "Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => 'hidden'});"
               " document.dispatchEvent(new Event('visibilitychange'))")
    hidden = saved(second)
    env.visit(first, ARCHIVE, wait=False)
    check(f"nor does a tab that listened before and then paused ({newer:.1f}, {hidden}, {saved(second)})",
          abs(hidden - newer) < 0.01 and abs(saved(second) - newer) < 0.01)
    env.close()

    # The short recording, because Firefox may report no end of the long one.
    first = env.open(PILOT)
    play(first, 0.6)
    finished = until(first, "audio.ended && Object.keys(localStorage).length === 0", 15)
    second = env.tab(first.context)
    env.visit(second, PILOT)
    play(second, 0.6)
    pause(second)
    there = position(second)
    recorded(second, there - 0.01, there + 0.01, PREFIX + "%2Fshow%2F/local-show/pilot")
    newer = entries(second)
    env.visit(first, ARCHIVE, wait=False)
    first.close(run_before_unload=True)
    second.wait_for_timeout(300)
    check(f"after one tab finished and the other played again, closing the first keeps the record ({newer} {entries(second)})",
          finished and len(newer) == 1 and entries(second) == newer)


def usable(env, page, what):
    """The player, links and copying work, whatever the storage does."""
    playing = listen(page) and pause(page)
    seek(page, 100)
    run(page, "location.hash = '#t=200'")
    linked = paused_at(page, 200)
    run(page, TAKEN)
    page.locator(COPY).click()
    copied = evaluate(page, "__copies.map(c => c.text)") == [ORIGIN + LONG + "#t=200"]
    check(f"{what}: plays, follows a link and copies, without a script error",
          playing and linked and copied and not env.errors, "simulated")


def failing_storage(env):
    for what, init in FAILING.items():
        # Only a working setItem can put a record there before the page scripts.
        page = env.open(ARCHIVE, wait=False, init=init)
        run(page, "try { localStorage.setItem('unrelated', 'kept') } catch (error) {}")
        env.visit(page, LONG)
        page.wait_for_timeout(300)
        starts = at_start(page)
        listen(page)
        pause(page)
        env.reload(page)
        page.wait_for_timeout(300)
        usable(env, page, what)
        seek(page, 14497)
        listen(page)
        until(page, "audio.ended", 8)
        env.reload(page)
        check(f"{what}: completion and reloads go on without an error", starts and not env.errors, "simulated")
        env.close()

    page = seeded(env, init=FAILING["a failing removal"])
    page.locator(RESTART).click()
    check("a failing removal: Start over still plays from the start",
          until(page, "!audio.paused && audio.currentTime > 0.3 && audio.currentTime < 5", 15) and not env.errors, "simulated")
    env.close()

    page = seeded(env)
    run(page, "Storage.prototype.setItem = () => { throw new DOMException('full', 'QuotaExceededError'); };")
    listen(page)
    pause(page)
    check("a full storage keeps the older record", saved(page) == SAVED_AT and not env.errors, "simulated")


def corrupt_records(env):
    page = env.open(ARCHIVE, wait=False)
    wrong = []
    for record in CORRUPT:
        env.visit(page, ARCHIVE, wait=False)
        run(page, "localStorage.clear()")
        store(page, record)
        evaluate(page, "localStorage.setItem('unrelated', 'kept')")
        env.visit(page, LONG)
        page.wait_for_timeout(200)
        ignored = at_start(page)
        usable(env, page, f"record {record}")
        kept = entries(page)
        if not ignored or ["unrelated", "kept"] not in kept:
            wrong.append((record, ignored, kept))
    check(f"records that are not a position are ignored, and other keys stay {wrong}", not wrong and not env.errors, "simulated")


def record_content(env):
    page = env.open(LONG)
    seek(page, 100)
    listen(page)
    pause(page)
    there = position(page)
    recorded(page, there - 0.01, there + 0.01)
    got = entries(page)
    check(f"after a pause there is one record, of the position alone {got}",
          len(got) == 1 and got[0][0] == KEY and re.fullmatch(r'\{"position":\d+(\.\d{1,3})?\}', got[0][1]))
    check("nothing else is stored: no session storage, no cookie",
          entries(page, "sessionStorage") == [] and page.context.cookies() == [])
    env.reload(page)
    page.wait_for_timeout(300)
    check("nor after a reload while paused", entries(page) == got and entries(page, "sessionStorage") == [])


def identity(env):
    for scenario in (same_and_other, two_sites, without_identity, two_tabs, failing_storage, corrupt_records,
                     record_content):
        scenario(env)
        env.close()


# --- Continuation after a reload ------------------------------------------

# Counts the calls of play() in each document.
COUNTED = """window.__plays = 0; (original => HTMLMediaElement.prototype.play = function () {
    __plays++; return original.call(this); })(HTMLMediaElement.prototype.play);"""
# A browser that refuses to start without a click, simulated.
REFUSING = """addEventListener('click', () => window.__clicked = true, true);
    window.__plays = 0; (original => HTMLMediaElement.prototype.play = function () { __plays++;
        return window.__clicked ? original.call(this) : Promise.reject(new DOMException('no', 'NotAllowedError'));
    })(HTMLMediaElement.prototype.play);"""
HIDDEN = """if (sessionStorage.getItem('test-hidden'))
    Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => 'hidden'});"""
# Settings of a browser that lets a page start sound by itself, or never.
ALLOWING = {"chromium": {"args": ["--autoplay-policy=no-user-gesture-required"]},
            "firefox": {"firefox_user_prefs": {"media.autoplay.default": 0}}}
STRICT = {"chromium": {"args": ["--autoplay-policy=document-user-activation-required"]},
          "firefox": {"firefox_user_prefs": {"media.autoplay.default": 5, "media.autoplay.blocking_policy": 2}}}


def playing_reload(env, init=COUNTED, browser=None):
    """Reload a page while it plays. Returns it and where it was."""
    page = env.open(LONG, init=init, browser=browser)
    seek(page, 600)
    listen(page, 1)
    before = position(page)
    env.reload(page)
    page.wait_for_timeout(1500)
    return page, before


def outcome(page):
    return evaluate(page, """[audio.paused, audio.currentTime, window.__plays, !!document.querySelector('[data-podcast-saved]'),
        document.activeElement === document.body]""")


def goes_on(page, before):
    paused, now, plays, note, unfocused = outcome(page)
    return not paused and before - 0.3 <= now < before + 10 and plays == 1 and not note and unfocused


def refused(page, before):
    paused, now, plays, note, unfocused = outcome(page)
    return paused and abs(page.evaluate("document.querySelector('podcast-player').position") - before) < 1 \
        and plays == 1 and note and unfocused


def real_autoplay(env):
    for what, options in (("the browser as Playwright starts it", None), ("a browser with a strict autoplay policy", STRICT)):
        with env.launch(**(options[env.engine] if options else {})) as browser:
            page, before = playing_reload(env, browser=browser)
            got = outcome(page)
            happened = "plays on" if not got[0] else "refused, offered"
            print(f"note {env.engine}, {what}: reload while playing at {before:.2f}: {happened}; "
                  f"paused, position, play() calls, note, focus on body: {got}", flush=True)
            check(f"{what}: a reload while playing goes on, or offers the position, after one play() call ({happened})",
                  goes_on(page, before) or refused(page, before))
            check(f"{what}: the evidence in session storage is used up", entries(page, "sessionStorage") == [])
            if got[0]:
                check(f"{what}: Play then works there", listen(page) and before < position(page) < before + 10
                      and page.locator(NOTE).count() == 0)


def allowed(env):
    with env.launch(**ALLOWING[env.engine]) as browser:
        page, before = playing_reload(env, browser=browser)
        check(f"autoplay allowed: plays again near the same position with one play() call ({before:.2f} -> {outcome(page)})",
              goes_on(page, before))
        check("autoplay allowed: the position is saved again", recorded(page, before, before + 15))
        env.reload(page)
        page.wait_for_timeout(1000)
        check("and again after the next reload", outcome(page)[0] is False and outcome(page)[2] == 1)
        pause(page)
        env.reload(page)
        page.wait_for_timeout(1000)
        check(f"after a pause, the next reload does not {outcome(page)}", outcome(page)[0] and outcome(page)[2] == 0)


def refusal(env):
    page, before = playing_reload(env, init=REFUSING)
    got = outcome(page)
    check(f"refused: one call only, the position is kept, the note is shown, no focus change {got}",
          refused(page, before), "simulated")
    check("refused: nothing is reported as a failure", shows(page, STATUS, "") and not env.errors, "simulated")
    page.wait_for_timeout(1000)
    check("refused: no second try", outcome(page)[2] == 1, "simulated")
    check("refused: Play works, from there", listen(page) and before < position(page) < before + 10
          and outcome(page)[2] == 2 and page.locator(NOTE).count() == 0, "simulated")


def never_asked(env):
    """Each case, where a browser that allows autoplay must not be asked to play."""
    with env.launch(**ALLOWING[env.engine]) as browser:
        def started(init=COUNTED):
            page = env.open(LONG, init=init, browser=browser)
            seek(page, 600)
            listen(page, 1)
            return page

        def silent(page, what, wanted=None, kind="real"):
            page.wait_for_timeout(1000)
            paused, now, plays = evaluate(page, "[audio.paused, player.position, window.__plays]")
            check(f"{what}: no play() call ({plays}), paused at {now:.2f}",
                  paused and plays == 0 and (wanted is None or abs(now - wanted) < 1), kind)

        page = started()
        pause(page)
        there = position(page)
        env.reload(page)
        silent(page, "paused before the reload", there)
        env.close()

        page = env.open(PILOT, init=COUNTED, browser=browser)
        play(page, 0)
        until(page, "audio.ended", 20)
        env.reload(page)
        silent(page, "completed before the reload", 0)
        env.close()

        page = started()
        run(page, "history.replaceState(null, '', '#t=1240.5')")
        env.reload(page)
        silent(page, "a reload with a link to a time", 1240.5)
        check("and the evidence is used up by it", entries(page, "sessionStorage") == [])
        env.reload(page)
        silent(page, "the reload after that")
        env.close()

        for what, away, back in (
            ("left for another episode and came back by its address", PILOT, lambda page: env.visit(page, LONG)),
            ("left for a page without the player and came back by its address", ARCHIVE, lambda page: env.visit(page, LONG)),
            ("left and came back by a link", ARCHIVE,
             lambda page: (page.locator("a[href$='/@example-show/episodes/long/']").first.click(),
                           page.wait_for_selector(PANEL, state="attached"))),
            ("left and came back with Back", ARCHIVE,
             lambda page: (page.go_back(wait_until="commit"), page.wait_for_selector(PANEL, state="attached"))),
        ):
            page = started()
            env.visit(page, away, wait=False)
            page.wait_for_timeout(200)
            back(page)
            silent(page, what)
            env.close()

        # A reload that shows another episode than the one that played.
        for what, path in (("another episode", "/radio/@example-show/episodes/getting-started/"),
                           ("another show, same episode ID", NAMESAKE)):
            page = started()
            evaluate(page, "history.replaceState(null, '', arg)", path)
            env.reload(page)
            silent(page, f"a reload into {what}", 0)
            env.close()

        page = started()
        env.visit(page, ARCHIVE, wait=False)
        other = env.tab(page.context)
        env.visit(other, LONG)
        silent(other, "a fresh tab with the same record")
        env.reload(other)
        silent(other, "a reload of that tab")
        env.close()

        # Records of continuation that are written by hand.
        page = seeded(env, init=COUNTED, browser=browser)
        now = "Date.now()"
        for what, record, wanted in (
            ("a fresh one", f"JSON.stringify({{key: {KEY!r}, at: {now}}})", 1),
            ("one older than 30 s", f"JSON.stringify({{key: {KEY!r}, at: {now} - 31000}})", 0),
            ("one from the future", f"JSON.stringify({{key: {KEY!r}, at: {now} + 60000}})", 0),
            ("one for another key", f"JSON.stringify({{key: {KEY + '-other'!r}, at: {now}}})", 0),
            ("time as text", f"JSON.stringify({{key: {KEY!r}, at: String({now})}})", 0),
            ("time as an array", f"JSON.stringify({{key: {KEY!r}, at: [{now}]}})", 0),
            ("one without a time", f"JSON.stringify({{key: {KEY!r}}})", 0),
            ("null", "'null'", 0), ("not JSON", "'x'", 0), ("an empty object", "'{}'", 0),
        ):
            env.visit(page, ARCHIVE, wait=False)
            store(page, SAVED_AT)
            env.visit(page, LONG)
            run(page, f"sessionStorage.setItem('{CONTINUE}', {record})")
            env.reload(page)
            page.wait_for_timeout(700)
            paused, plays = evaluate(page, "[audio.paused, window.__plays]")
            left = entries(page, "sessionStorage")
            check(f"record of continuation, {what}: {wanted} play() call ({plays})",
                  plays == wanted and paused == (wanted == 0) and left == [] and not env.errors, "simulated")
        env.close()

        page = started(init=COUNTED + HIDDEN)
        before = position(page)
        run(page, "sessionStorage.setItem('test-hidden', '1')")
        env.reload(page)
        silent(page, "a hidden document", before, "simulated")
        check("a hidden document: the position is offered", page.locator(NOTE).count() == 1, "simulated")
        env.close()

        env.server.fault(".mp3", "stall")
        page = seeded(env, init=COUNTED, browser=browser)
        page.locator(PLAY).click()
        page.wait_for_timeout(1000)
        pending = evaluate(page, "!audio.paused && audio.readyState === 0 && window.__plays === 1")
        env.reload(page)
        silent(page, f"only a pending play() before the reload ({pending})", SAVED_AT)
        check("and the record is unchanged", pending and saved(page) == SAVED_AT)
        env.close()


def late_script(env):
    server = env.server
    for what, act, wanted in (
        ("a position chosen with seek()", "player.seek(600)", 600),
        ("the start chosen with seek()", "player.seek(0)", 0),
        ("a position written to the element", "audio.currentTime = 600", 600),
        ("playback that has begun", None, None),
        ("nothing done", "", SAVED_AT),
    ):
        page = env.open(ARCHIVE, wait=False)
        store(page, SAVED_AT)
        server.fault("/podcasts/position.", "delay", 3, suffix=".js")
        env.visit(page, LONG, wait=False, goto="commit")
        page.wait_for_selector("audio", state="attached")
        ready = until(page, "!!player && typeof player.seek === 'function'", 2)
        if act is None:
            ready = play(page, 0.3) and ready
        elif act:
            run(page, act)
        early = not evaluate(page, "audio.hasAttribute('data-podcast-position')")
        ran = until(page, "audio.hasAttribute('data-podcast-position')", 10)
        page.wait_for_selector(PANEL, state="attached")
        page.wait_for_timeout(500)
        if wanted is None:
            kept = evaluate(page, "!audio.paused && audio.currentTime > 0.5 && audio.currentTime < 30")
        else:
            kept = paused_at(page, wanted)
        noted = page.locator(NOTE).count()
        check(f"late position script, {what}: " + ("the saved position is offered" if act == "" else "not moved, no note"),
              ready and early and ran and kept and noted == (1 if act == "" else 0))
        if act is None:
            until(page, "audio.currentTime > 4", 10)
            pause(page)
            check(f"late position script, {what}: the record that was never offered survives (saved {saved(page)})",
                  saved(page) == SAVED_AT)
            run(page, "location.hash = '#t=300'")
            there = until(page, "audio.currentTime === 300 && !audio.seeking", 5)
            page.wait_for_timeout(300)
            check(f"also when a link to a time is followed, but not listened to (saved {saved(page)})",
                  there and saved(page) == SAVED_AT)
            seek(page, 600)
            check("and a later choice is saved", recorded(page, 599.9, 600.1))
        env.close()

    page = env.open(ARCHIVE, wait=False)
    store(page, SAVED_AT)
    server.fault("/podcasts/position.", "delay", 4, suffix=".js")
    env.visit(page, LONG, wait=False, goto="commit")
    page.wait_for_selector("audio", state="attached")
    until(page, "!!player && typeof player.seek === 'function'", 2)
    begun = play(page, 1.5)
    run(page, FAILURE)
    early = not evaluate(page, "audio.hasAttribute('data-podcast-position')")
    until(page, "audio.hasAttribute('data-podcast-position')", 10)
    failed = shows(page, PLAY + " span", strings(page)["retry"])
    again = listen(page, 1)
    pause(page)
    check(f"late position script, playback that has failed, and Try again: the record survives (saved {saved(page)})",
          begun and early and failed and again and position(page) < 30 and saved(page) == SAVED_AT, "simulated")
    env.close()

    # The other way round: a choice after the offer, before anything is loaded.
    page = seeded(env)
    seek(page, 600)
    gone = page.locator(NOTE).count() == 0
    check("a choice over the offer wins over late metadata, and takes the note away",
          gone and listen(page) and 600 < position(page) < 610)


# --- Back/forward cache ---------------------------------------------------

def cached_page(env):
    """Leave and go back in a browser that may keep the page."""
    # Chromium needs its full build with the new headless mode for this.
    options = ({"channel": "chromium", "ignore_default_args": ["--disable-back-forward-cache"]} if env.engine == "chromium" else
               {"firefox_user_prefs": {"browser.sessionhistory.max_total_viewers": -1}})
    with env.launch(**options) as browser:
        init = COUNTED + "addEventListener('pageshow', e => window.__persisted = e.persisted);"
        for playing in (False, True):
            state = "playing" if playing else "paused"
            env.server.cache = True
            page = env.open(LONG, init=init, browser=browser)
            seek(page, 600)
            listen(page, 1)
            if not playing:
                pause(page)
            run(page, "window.__same = audio;" + WRAP)
            before = position(page)
            env.visit(page, ARCHIVE, wait=False)
            page.wait_for_timeout(300)
            page.go_back(wait_until="commit")
            page.wait_for_selector(PANEL, state="attached")
            page.wait_for_timeout(1000)
            persisted = evaluate(page, "window.__persisted === true && window.__same === audio")
            paused, now, plays = evaluate(page, "[audio.paused, audio.currentTime, window.__plays]")
            print(f"note {env.engine}: left while {state}, back/forward cache used: {persisted}; paused {paused}, "
                  f"position {before:.2f} -> {now:.2f}, play() calls {plays}", flush=True)
            kind = "real"
            if env.engine == "chromium":
                check(f"back/forward cache, left while {state}: the page is kept", persisted)
            if not persisted:
                # Playwright's Firefox does not keep pages, so only the events are sent.
                kind = "simulated"
                env.visit(page, LONG)
                seek(page, 600)
                listen(page, 1)
                if not playing:
                    pause(page)
                run(page, WRAP + "window.__plays = 0;")
                before = position(page)
                run(page, """dispatchEvent(new PageTransitionEvent('pagehide', {persisted: true}));
                    dispatchEvent(new PageTransitionEvent('pageshow', {persisted: true}));""")
                page.wait_for_timeout(500)
                paused, now, plays = evaluate(page, "[audio.paused, audio.currentTime, window.__plays]")
                plays += 1  # the one of the click, which is not counted here
            check(f"back/forward cache, left while {state}: the same live player at its position, no second play() "
                  f"({before:.2f} -> {now:.2f}, paused {paused}, {plays} calls)",
                  before - 0.3 <= now < before + 3 and plays == 1 and (playing or paused) and followed(page, [])
                  and page.locator(NOTE).count() == 0, kind)
            check(f"back/forward cache, {state}: the evidence for a reload is gone",
                  entries(page, "sessionStorage") == [], kind)
            run(page, "location.hash = '#t=300'")
            check(f"back/forward cache, {state}: a new fragment is followed with one seek", followed(page, [300]), kind)
            run(page, "location.hash = '#t=400'")
            check(f"back/forward cache, {state}: and the next one, no duplicate listeners", followed(page, [400]), kind)
            env.close()


# --- The note -------------------------------------------------------------

def note_fits(page, what, width):
    fits(page, what, width)
    r = box(page, RESTART)
    check(f"{what}: the note and Start over are inside, the button at least 24 px",
          page.locator(RESTART).is_visible() and r["left"] >= 0 and r["right"] <= width and min(r["width"], r["height"]) >= 24
          and box(page, NOTE)["bottom"] <= box(page, PANEL)["top"] + 1)


def note_layout(env):
    mobile = {"is_mobile": True} if env.engine == "chromium" else {}
    for path, language in ((LONG, "en"), (RUSSIAN, "ru")):
        for size, css in (("", ""), ("200% text, ", "html { font-size: 200% }")):
            env.server.css = css
            page = seeded(env, path, width=320, height=700, has_touch=True, **mobile)
            note_fits(page, f"{size}{language} 320 touch with the note", 320)
            if not css:
                accessible(page, f"{language} 320 with the note")
                name = page.locator(NOTE).aria_snapshot()
                page.locator(PLAY).focus()
                page.keyboard.press("Shift+Tab")
                check(f"{language}: Start over has its name, and comes before the player in the tab order ({name!r})",
                      f'button "{NOTES[language][1]}"' in name and focused(page, RESTART))
                page.locator(RESTART).tap()
                check(f"{language}: a tap on Start over plays from the start",
                      until(page, "!audio.paused && audio.currentTime > 0.3 && audio.currentTime < 5", 15)
                      and page.locator(NOTE).count() == 0)
            env.close()

    page = seeded(env, width=320, height=700, color_scheme="dark")
    ratios = evaluate(page, CONTRAST.replace(".podcast-player :is(span, select)", "[data-podcast-saved] :is(p, button)"))
    check(f"dark: the contrast of the note is at least 4.5 {[round(r, 2) for r in ratios]}",
          len(ratios) == 2 and min(ratios) >= 4.5)
    env.close()

    # The compact view needs a start, which takes the note away, unless the start fails.
    page = seeded(env, width=320, height=500)
    reach_end(page)
    check("before a start there is no compact view; the note stays above the player",
          not evaluate(page, COMPACT) and box(page, NOTE)["bottom"] <= box(page, PANEL)["top"] + 1)
    scroll(page, 0)
    page.locator(PLAY).click()
    until(page, "audio.currentTime > 4323.5", 15)
    reach_end(page)
    check("after Play the note is gone and the compact view comes as usual",
          page.locator(NOTE).count() == 0 and compact(page) and above_bar(page))
    env.close()

    env.server.fault(".mp3", "404")
    page = seeded(env, width=320, height=500)
    page.locator(PLAY).click()
    shows(page, PLAY + " span", strings(page)["retry"], 10)
    reach_end(page)
    state = evaluate(page, COMPACT)
    inside = box(page, PANEL)
    check(f"a failed start with the note out of view (compact {state}): the panel is in place, the note kept",
          page.locator(NOTE).count() == 1 and (not state or (abs(inside["bottom"] - 500) < 1 and above_bar(page))))


def without_enhancement(env):
    env.server.css = ":root { --podcast-player: none }"
    page = env.open(ARCHIVE, wait=False)
    store(page, SAVED_AT)
    env.visit(page, LONG, wait=False)
    page.wait_for_timeout(700)
    state = evaluate(page, "[audio.controls, audio.paused, audio.currentTime, !!document.querySelector('.podcast-player')]")
    noted = page.locator(NOTE).count()
    check(f"--podcast-player: none: the native control at the saved position, and the note {state}",
          state == [True, True, SAVED_AT, False] and noted == 1 and not env.errors)
    run(page, "audio.play()")
    check("--podcast-player: none: it plays from there and saves",
          until(page, f"audio.currentTime > {SAVED_AT + 0.5}", 15) and recorded(page, SAVED_AT, SAVED_AT + 5))
    env.close()

    # The browser's control and other scripts move the recording without seek().
    for what, css, fragment in (("the saved position", "", ""), ("a link", "", "#t=1240.5"),
                                ("the saved position, native control", ":root { --podcast-player: none }", "")):
        env.server.css = css
        page = env.open(ARCHIVE, wait=False)
        store(page, SAVED_AT)
        env.visit(page, LONG + fragment, wait=False)
        page.wait_for_timeout(500)
        run(page, "audio.play(); audio.addEventListener('playing', () => { audio.currentTime = 100; }, {once: true})")
        heard = until(page, "!audio.seeking && audio.currentTime > 100.7 && audio.currentTime < 110", 15)
        run(page, "audio.pause()")
        check(f"moved back from {what} by another script before anything was heard: saved there",
              heard and recorded(page, 100.5, 110))
        env.close()

    page = env.open(ARCHIVE, wait=False, java_script_enabled=False)
    env.visit(page, LONG, wait=False)
    check("without JavaScript: the native control, no note",
          evaluate(page, "audio.controls && audio.currentTime === 0") and page.locator(NOTE).count() == 0
          and not page.query_selector(PANEL))


def resume(env):
    for scenario in (real_autoplay, allowed, refusal, cached_page, note_layout, without_enhancement):
        scenario(env)
        env.close()


def continuation(env):
    """When nothing may start, and what may not be moved."""
    for scenario in (never_asked, late_script):
        scenario(env)
        env.close()


GROUPS = {"enhancement": enhancement, "playback": playback, "compact": compact_view, "failures": failures, "seeking": seeking,
          "layout": layout, "links": links, "sharing": sharing,
          "progress": progress, "finishing": finishing, "identity": identity, "resume": resume, "continuation": continuation}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--radio", required=True)
    parser.add_argument("--show", required=True)
    parser.add_argument("--engine", choices=["chromium", "firefox"], required=True)
    parser.add_argument("--group", choices=GROUPS, required=True)
    parser.add_argument("--shots")
    args = parser.parse_args()
    server = Server({"radio": os.path.abspath(args.radio), "show": os.path.abspath(args.show)})
    threading.Thread(target=server.serve_forever, daemon=True).start()
    started = time.monotonic()
    with sync_playwright() as p:
        browser = getattr(p, args.engine).launch(proxy=PROXY)
        env = Env(p, browser, args.engine, server, args.shots)
        try:
            GROUPS[args.group](env)
            env.close()
        except Exception:
            traceback.print_exc(file=sys.stdout)
            pages.clear()
            check("the group ran to its end, see the traceback above", False)
        browser.close()
    server.shutdown()
    print(f"{args.engine} {args.group}: {results['ok']} ok, {results['FAIL']} failed, {time.monotonic() - started:.0f} s")
    sys.exit(1 if results["FAIL"] else 0)


if __name__ == "__main__":
    main()
