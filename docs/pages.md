# Pages

What the module's pages have, and how a site or theme fits them in. The content
behind them is described in [authoring](authoring.md).

## Minimal integration

Your site or theme needs `layouts/baseof.html` with a `main` block. The module's
templates define only that block. To add their style and script, call
`podcasts/head.html` in `<head>`:

```go-html-template
<!DOCTYPE html>
<html lang="{{ site.Language.Locale }}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{ .Title }}</title>
  {{ partial "podcasts/head.html" . }}
</head>
<body>
  <main>{{ block "main" . }}{{ end }}</main>
</body>
</html>
```

Pass it the page, and do not call it with `partialCached`. It prints:

| On | What |
|---|---|
| Show, episode, archive, links, follow and [credits index](authoring.md#list-all-contributors) pages | A link to the module's style sheet |
| Episode pages | Also the style sheet and the two scripts of the [player](player.md), the scripts with `defer` |
| Pages with a [copy button](#fediverse) | Also its script, with `defer` |
| Any other page | Nothing |

All files are fingerprinted and have an `integrity` attribute.

Without the partial the pages work, unstyled. Texts, links, the audio control of
the browser and the technical details need none of these files. Only the copy
button stays hidden, and an episode has no [player](player.md) of the module.

## What each page has

**Show.** Banner, artwork, title and author; the [text](#text-and-imported-content);
a link to the latest episode and to the feed, with the feed address; listening
platforms; links to the other pages of the show; episodes; social profiles;
[how to follow](#fediverse); credits, license, facts about the show and technical
details.

With an [archive page](#optional-pages), the show page lists the five newest
episodes and links to all of them. Without one it lists every episode, so give a
long show an archive.

**Archive.** Every episode, newest first, with a heading for each year. It loads
no audio and no images of episodes.

**Links.** The feed, listening platforms, social profiles and the Fediverse
handle. If the language has no follow page, it has the complete instructions.

**Follow.** The complete instructions.

Archive, links and follow pages also have their own title and text, a link back to
the show and links to each other. A show or episode page shows these links only if
the language has such a page.

**Episode.** A link to the show and to its archive; title; a line with date,
duration, season, number, "Trailer" or "Bonus", and "Explicit"; the spoken
languages; the [player](player.md)
with a link to the file; artwork; text; chapters file and transcripts; credits,
license, platforms, discussion and technical details. A banner comes before the
title.

The latest episode is the first of the [order](authoring.md#ordering). A preview
includes scheduled episodes, so there it can be one that is not out yet.

Sections without data are left out. Technical details are closed until the reader
opens them: identifiers, publication time, explicit flags and, for each file,
media type, size in bytes and SHA-256 digest.

## Optional pages

Which pages a show can have, and which show a page belongs to, is described under
[pages of a show](authoring.md#pages-of-a-show). For a show in
`content/@example-show/`:

`content/@example-show/episodes/_index.md`:

```yaml
---
title: All episodes
type: podcast-archive
outputs: [html]
---
```

`content/@example-show/links.md`:

```yaml
---
title: Listen and subscribe
type: podcast-links
---
```

`content/@example-show/follow.md`:

```yaml
---
title: Follow us
type: podcast-follow
---
```

The paths are yours, and `url:` sets another address, as for
[any page](authoring.md#routes):

```yaml
---
title: Listen and subscribe
type: podcast-links
url: /listen/
---
```

Each language needs its own page. There is no fallback to a page in another
language: the module links one only in its own language, and in the other
languages the show page already has the same content.

**A show that is not translated.** If a top-level show directory has no
`_index.md` in some language but has other pages below it, such as an archive,
Hugo makes an ordinary section of it there, and a navigation that looks the show
up with `GetPage` finds that section. Translate the `_index.md` or leave these
pages out in that language.

**A section as archive.** Hugo gives a section an RSS file of its own,
`index.xml`, unless `outputs` says otherwise; `outputs: [html]` prevents that for
the archive. The show section has such a file too. It is not the podcast feed, and
it lists the regular pages directly in the section. Without
`episodes/_index.md`, these include the episodes below `episodes/`. With it,
`episodes/` is a section of its own, so they leave that file. The podcast feed
does not change.

## Fediverse

A show with [`fediverse`](authoring.md#fediverse) has instructions for following
it from a server such as Mastodon: the handle as text, a link to the profile and
three steps. On a links page with a follow page in the same language, the steps
are replaced by a link to that page.

The "Copy handle" button appears only if the script runs and the browser offers
the clipboard, which it does in a secure context (`https`, or `localhost`). A
message says that the handle is copied. If the browser refuses, the message asks
the reader to select the handle and copy it by hand. The focus does not move.

The module does not look up or check the account, and the pages make no request
to it or to any instance.

## Appearance

The style sheet applies only inside `.podcast`. It uses the fonts of your site and
derives its colours from the text colour, so it follows a light or dark theme. Set
these custom properties on `.podcast` or above it:

| Property | Default | Sets |
|---|---|---|
| `--podcast-accent` | text colour | Focus outline, main button, current page |
| `--podcast-gap` | `1.5rem` | Space between parts |
| `--podcast-radius` | `0.375rem` | Corners |
| `--podcast-width` | `100%` | Largest width of a page |

To change more:

- Add rules in your own style sheet.
- Replace a file in `assets/podcasts/`, such as `podcasts.css`, with a file of the
  same path in your site. The [player](player.md#fit-it-into-a-theme) has files of
  its own.
- Override a template with one of the same path, for example
  `layouts/_partials/podcasts/show-page.html`. You then miss later changes of the
  module's template.

Wide code and tables in a text do not widen the page. A long line of fenced code
scrolls within its block, and one of indented code wraps. A text with a table
scrolls sideways as a whole, also by keyboard. Without a script the module cannot
tell whether the table fits, so such a text is always a keyboard stop. All this
needs the module's style, so call [`podcasts/head.html`](#minimal-integration).

### Content Security Policy

The pages have no inline styles or scripts, so a strict policy works:

| Directive | Must allow |
|---|---|
| `style-src`, `script-src` | Your site, for the files above. |
| `media-src` | Where the audio is: your site, the [media host](hosting.md#local-and-s3-media-together) of S3 files and the addresses of [legacy URLs](assets.md#legacy-urls). |
| `img-src` | The same places, for artwork, banners and pictures of people. |

Media addresses are absolute. So allow the address of your base URL too if the
site can also be reached under another one. `hugo server` needs an inline script
for live reload; the example sites leave the policy out there.

## Interface strings

The module has strings in English and Russian. A string in your site's `i18n`
replaces that of the module; keep its `{{ ... }}` placeholders. For another
language, copy the module's `i18n/en.toml` to `i18n/<language>.toml` and
translate it. See [translations](authoring.md#translations).

If you have your own copy, compare it with `i18n/en.toml` after an update. For the
default content language, the build fails and names the missing strings of these
pages, and of the credits index if you have one. It does not report other missing
strings.

Another language takes a missing string from the default content language without
a word. This is Hugo's rule, and useful for a regional variant that changes only a
few strings. To list such strings, run `podcasts prepare` and then
`hugo --printI18nWarnings`, which prints a line for each:

```text
WARN  i18n|MISSING_TRANSLATION|ru|podcasts_listen
```

The module keeps these strings only for copies of earlier templates; its own
pages do not use them: `podcasts_back_to_show`, `podcasts_episode_type`,
`podcasts_episode_number`, `podcasts_duration` and `podcasts_audio`.

## Text and imported content

The text of a page is its Markdown body. Without one it is the `description` of
the front matter. The [feed](feeds.md#text) follows the same rule.

| Source | Treated as |
|---|---|
| Markdown body | **Trusted.** Hugo executes it: shortcodes and render hooks run. |
| `description` | Plain text. The page and the feed escape it; nothing in it runs. |
| Titles, names and other strings | Plain text. |

Hugo's defaults help with a body: raw HTML is omitted, a link to a `javascript:`
address leads nowhere, and HTML content files are refused. Do not rely on them for
text from elsewhere, because shortcodes in it still run.

### Rules for an importer

- Write front matter with a YAML, TOML or JSON serializer, never by joining
  strings.
- Put foreign text into `description` and leave the body empty. Never copy it into
  the body.
- To keep formatting, you are making a trusted body out of foreign text. First
  sanitize the HTML against an allow-list of elements, attributes and address
  schemes. Then convert it to Markdown, escaping Markdown syntax in its text.
- Last, neutralize Hugo's shortcode delimiters, which an HTML sanitizer keeps:
  write `{{<` as `{{&lt;` and `{{%` as `{{&#37;`. In code spans and blocks these
  would be shown as written; use Hugo's `{{</* name */>}}` form there, or leave
  the delimiters out.
- Keep Goldmark's `unsafe` off and Hugo's `security.allowContent` as it is.

An episode as an importer writes it, with JSON front matter:

```json
{
  "title": "Episode 12: \"Loose ends\"",
  "type": "podcast-episode",
  "date": "2019-07-10T18:00:00+00:00",
  "description": "Notes with <b>tags</b> and {{< braces >}} stay text.",
  "podcast": {
    "id": "loose-ends",
    "guid": {"value": "urn:example:12", "isPermaLink": false},
    "audio": "talks/12.mp3"
  }
}
```

### Checked addresses

The build checks every address in podcast fields and data. Except as noted below,
each must be an absolute `http` or `https` URL, percent-encoded, without a user name, password or
signature query parameter. This covers `url` of people, licenses, links and
discussions, `hubs`, the Fediverse `profile` and `legacyURL`.

- Funding links, license `terms` and the `rootURI` of a discussion with a
  `protocol` must use `https`. So must `media.s3.publicBaseURL`.
- A `rootURI` without a `protocol` may use any scheme. Pages show it as text, not
  as a link.
- Addresses inside chapters files have [their own rules](chapters-transcripts.md#checks).

Addresses in a Markdown body are not checked.

## Markup for scripts

Scripts, such as the module's own player, can rely on these `data-` attributes. They and their
meaning are meant to stay. Class names, the order and nesting of elements and the
visible texts can change with any update.

| Selector | Meaning |
|---|---|
| `[data-podcast-episode-page]` | The episode page; the value is the episode ID. |
| `[data-podcast-episode-show]` | On the same element: the show ID. |
| `[data-podcast-page]` | An `archive`, `links` or `follow` page. |
| `article[data-podcast-show]` | A show page; the value is the show ID. `a[data-podcast-show]` links to a show. |
| `section[data-podcast-audio] audio` | The recording. See [scripts that use the player](player.md#scripts-that-use-the-player). |
| `[data-podcast-asset]` | The [asset reference](assets.md#inventory) of a link, image or audio control. A link has the media type in `type`. |
| `section[data-podcast-chapters]`, `section[data-podcast-transcripts]`, `li[data-podcast-transcript]` | [Chapters and transcripts](chapters-transcripts.md#themes-and-players). |
| `li[data-podcast-episode]` | An episode in a list; the value is its ID. |
| `[data-podcast-latest]` | Link to the latest episode; the value is its ID. |
| `a[data-podcast-feed]` | Link to the feed. |
| `[data-podcast-duration]` | `<time>`; `datetime` has the exact seconds as `PT<seconds>S`. |
| `[data-podcast-season]`, `[data-podcast-number]` | Season and episode number. The latter holds `episodeDisplay` if the episode has one. |
| `[data-podcast-handle]` | The Fediverse handle. |
| `details[data-podcast-technical]` | Technical details. Inside: `data-podcast-guid`, `-permalink`, `-explicit`, `-effective-explicit`, `-discussion-root`, `-mime`, `-size`, `-digest`. |

An episode page has exactly one `<audio>` element from the module, with
`preload="none"`. Use it and add no second one.

## Changes for existing consumers

For scripts, styles and tests made for earlier pages of the module:

- Identifiers, publication time, explicit flags and the type, size and digest of
  files are now in the technical details. So is the discussion `rootURI`, and a
  discussion without `url` has no section.
- The text of `[data-podcast-duration]` is now readable, such as "1 h 2 min". The
  seconds are in `datetime`.
- Outside the technical details, a date has no time.
- The episode type is shown only for trailers and bonus episodes.
- The link to the feed has words as its text. The address is printed beside it.
- The style needs [`podcasts/head.html`](#minimal-integration).
- `[data-podcast-number]` holds `episodeDisplay` instead of the number if the
  episode has one.
- Own translations need the [new strings](#interface-strings), also those of the
  [player](player.md).
- The audio element is inside `<podcast-player>`, so it is no longer a child of the
  section.
- With `podcasts/head.html`, episode pages have a [player](player.md) in place of
  the browser's audio control. The audio element has no `controls` attribute while
  it works. You can [keep the browser's control](player.md#keep-the-browsers-control).
- The player opens [links to a time](player.md#links-to-a-time) and [saves the
  position](player.md#where-the-listener-stopped) in the browser. The build does not
  require the strings for this. Without them their parts are left out, or appear in the
  default content language.
- A copy of an older template of the module, such as `show-page.html` or
  `episode-page.html`, keeps its links to the media and its labels. The partials
  it calls are the current ones, so the episode list differs and, with an archive,
  has only the five newest. It lacks the new parts, so making the copy again from
  the current template is recommended. Under the current pages, an older copy of
  `image.html` or `asset-details.html` works too, but links some files twice.

## Limitations

- The [player](player.md#limitations) has limits of its own.
- Lists are not split into pages.
- The pages have not been tested by hand with a screen reader.
