# Feeds

The helper writes one podcast RSS 2.0 feed for every show. Apps and
directories read it to find the episodes.

## What is generated

| Feed | Where |
|---|---|
| Published | At the [`feedPath`](authoring.md#show-podcast-in-the-shows-_indexmd) of the show. After `build` it is below `build/podcasts/<profile>/public`. |
| Prepared copy | `build/podcasts/<profile>/feeds/<show ID>.xml`, written by `prepare` and `build`. |

`<profile>` is `production` or `preview`. The public address is the base URL
followed by the feed path.

- `feedPath` is `feed.xml` by default, next to the primary show page. With a
  leading `/`, it starts at the site root, below the base URL path.
- A relative `feedPath` moves when the address of the primary show page changes.
  Subscribers use the feed address, so keep it stable, for example with a path
  from the root.
- A show has one feed. [Translations](authoring.md#translations) create no more
  feeds or items. The feed is made from the pages in the primary language.
- Hugo's own feeds, such as `index.xml` of the site or of a show section, are
  not changed. They are not podcast feeds: do not give them to a directory.
- A show without episodes gets a feed without items. Directories reject it.

## Minimal example

This assumes a site that [imports the module](../README.md#use-in-your-site) and
has a `layouts/baseof.html`.

`hugo.toml`:

```toml
baseURL = "https://podcast.example.org/"
title = "My podcast"

[[module.imports]]
path = "git.skobk.in/skobkin/hugo-podcasts"
```

`content/my-show/_index.md`:

```yaml
---
title: My Show
type: podcast-show
podcast:
  id: my-show
---
A show about nothing in particular.
```

`content/my-show/episodes/pilot.md`:

```yaml
---
title: Pilot
type: podcast-episode
date: 2024-03-01T09:00:00+01:00
podcast:
  id: pilot
  guid: my-show-0001
  audio: pilot.mp3
---
Our first episode.
```

With `media/pilot.mp3` in place, `build` publishes the feed at
`https://podcast.example.org/my-show/feed.xml`. This is enough for a valid
build, but [not for a directory](#rss-and-directories).

## Example with two shows

Both shows are in one site with the `hugo.toml` above.

`content/daily/_index.md`, with the feed at
`https://podcast.example.org/daily/rss.xml`:

```yaml
---
title: Daily Notes
type: podcast-show
description: Short notes, every day.
podcast:
  id: daily
  feedPath: rss.xml            # next to the show page
  author: Example Studio
  owner:
    name: Example Studio
    email: studio@example.org  # public in the feed
  copyright: 2024 Example Studio
  explicit: false
  artwork: images/daily.png
  categories:
    - name: Technology
    - name: Society & Culture
      subcategories: [Documentary]
  hubs: ["https://hub.example.org/"]
---
```

`content/daily/episodes/first.md`, with a GUID that is not an address:

```yaml
---
title: First note
type: podcast-episode
date: 2024-04-01T07:00:00+02:00
podcast:
  id: first
  guid: "urn:example:daily:first"
  duration: 90
  audio: daily/first.mp3
---
Read the [show page](/daily/).
```

`content/talks/_index.md`, with the feed at
`https://podcast.example.org/feeds/talks.xml`:

```yaml
---
title: Long Talks
type: podcast-show
podcast:
  id: talks
  feedPath: /feeds/talks.xml   # from the site root
  showType: serial
  artwork: images/talks.png
---
Talks that take their time.
```

`content/talks/episodes/imported.md`, an episode from an older site. It keeps
its GUID, and its enclosure stays at the old address:

```yaml
---
title: An old talk
type: podcast-episode
date: 2019-07-10T18:00:00+00:00
podcast:
  id: imported
  guid:
    value: "https://old.example.net/?p=12"
    isPermaLink: false
  season: 1
  episode: 1
  audio:
    source: talks/imported.mp3
    legacyURL: https://old.example.net/audio/talk-1.mp3
---
Recorded in 2019.
```

The build does not create anything at a `legacyURL`. See
[legacy URLs](hosting.md#legacy-urls).

## Channel

| Element | Source | Left out |
|---|---|---|
| `title` | `title` of the primary show page | never |
| `link` | Address of that page | never |
| `description` | [Text](#text) of that page | never |
| `language` | `feedLanguage`, by default the locale of the page's language | never |
| `copyright` | `copyright` | if not set |
| `atom:link rel="self"` | Address of the feed | never |
| `atom:link rel="hub"` | One for each of the [`hubs`](#hubs) | without hubs, and in a preview |
| `image` (`url`, `title`, `link`) | `artwork`, title and address of the show | without `artwork` |
| `itunes:author` | `author` | if not set |
| `itunes:owner` | `owner.name` and `owner.email` | without `owner`; `itunes:email` without `email` |
| `itunes:image` | `artwork` | without `artwork` |
| `itunes:type` | `showType`, by default `episodic` | never |
| `itunes:category` | `categories`, with their subcategories nested | without `categories` |
| `category` | The same names as a flat list: each category, then its subcategories. A repeated name is written once. | without `categories` |
| `itunes:explicit` | `explicit` | if not stated |
| `itunes:block` | `Yes` in a preview | in production |
| `item` | One for each episode of the show, newest first | without episodes |

The channel can also have [Podcasting 2.0 tags](podcasting2.md). Other show
fields, such as `banner`, `platforms` and `social`, are not in the feed.

## Item

| Element | Source | Left out |
|---|---|---|
| `title` | `title` of the primary episode page | never |
| `link` | Address of that page | never |
| `guid` | `podcast.guid`, see [GUID](#guid) | only in a preview, if the episode has none |
| `pubDate` | Publication time (`publishDate`, or `date`) | never |
| `description` | [Text](#text) of that page | without text |
| `content:encoded` | The same text in full | with `description` |
| `enclosure` | The `audio` file, see [enclosures](#enclosures) | never |
| `itunes:episodeType` | `episodeType`, by default `full` | never |
| `itunes:season` | `season` | if not set or 0 |
| `itunes:episode` | `episode` | if not set or 0 |
| `itunes:duration` | `duration`, in seconds | if not set |
| `itunes:explicit` | `explicit` of the episode, otherwise of the show | if neither states it |
| `itunes:image` | `artwork` of the episode | if the episode declares none, or uses the same [`ref`](assets.md#forms) as the show |

An item can also have [Podcasting 2.0 tags](podcasting2.md), among them those
for [chapters and transcripts](chapters-transcripts.md). Other episode fields,
such as `banner` and `platforms`, are not in the feed.

## Text

Hugo renders the content of the pages for the feed, so shortcodes and render
hooks work. The templates of the show and episode pages are not part of it.

The text of a show or an episode is the first of these that is not empty:

1. The rendered content of its primary page.
2. The plain `description` in the front matter, escaped as HTML.
3. For a channel, its title. An item then has no text, unless it gets a chapter
   list.

Content of only comments, scripts, `style` elements and space is empty. Hugo
leaves a comment where it omits raw HTML from Markdown. The
[pages](pages.md#text-and-imported-content) follow the same rule.

Text is not truncated. Timestamps that you write stay as they are. With
`inlineChapters: auto`, a
[list of the chapters](chapters-transcripts.md#inline-chapters) follows the text
of an item.

These changes make the text independent of its page:

- Relative addresses become absolute, as seen from the primary page. This covers
  `href`, `xlink:href`, `src`, `srcset`, `imagesrcset`, `poster`, `cite`,
  `action`, `formaction`, `background`, `longdesc` and `data` of `object`.
- An address with a leading `/` starts at the server root. With Hugo's
  `canonifyURLs` or `relativeURLs`, it is relative to the base URL where Hugo
  does the same on the page: in `href`, `src`, `srcset`, `action` and
  `formaction`, but not in others such as `poster`.
- A link to a part of the page (`#...`) gets the address of the page. Other
  elements, such as those of an inline SVG, keep such a reference.
- Scripts, `style` elements and comments are removed. So are declarations such
  as `<!DOCTYPE>`.
- Line endings become LF, space around the text is removed, and a `<` that does
  not start markup is written as `&lt;`.

Addresses inside `style` attributes and `srcdoc` are not changed. Use absolute
ones there.

A character that XML cannot represent, such as most control characters, is an
error, also in titles and other fields. So is a comment, a tag or an element
like `<script>` that has no end, and the use of `resources.PostProcess` or
`templates.Defer`: Hugo completes their results only after the feed is written.

## GUID

Apps recognize an episode by its GUID.

| Written `guid` | In the feed |
|---|---|
| String or map without `isPermaLink`, value is a web address | No `isPermaLink` attribute, which means true |
| String or map without `isPermaLink`, any other value | `isPermaLink="false"` |
| `isPermaLink: false` | `isPermaLink="false"` |
| `isPermaLink: true`, value is a web address | `isPermaLink="true"` |
| `isPermaLink: true`, any other value | Error |

A web address starts with `http://` or `https://` and has a host name:
`https://?p=1` is not one. The build does not look at what follows the host and
the port, because old addresses cannot be corrected, and never requests it.

The value is the exact text that you wrote.

If you [rename a page](authoring.md#rename-a-page), `link`, a changed `title`
and relative addresses in the text follow the page. `guid`, `pubDate` and the
enclosure do not change.

## Enclosures

| Attribute | Value in the [inventory](assets.md#inventory) |
|---|---|
| `url` | `effectiveUrl`: `legacyURL` if set, otherwise the public URL |
| `length` | `size` in bytes |
| `type` | `mimeType` |

Two episodes of a show must not have the same audio address, also not through a
shared asset. Apps would take them for one download. Other shared assets, such
as artwork, are fine.

## Dates

`pubDate` is the publication time with its offset. The feed has no build date.
The same content, configuration, media and set of published episodes give the
same bytes. Text that a shortcode or a hook makes from the current time is the
exception.

## Hubs

```yaml
hubs: ["https://hub.example.org/"]
```

`hubs` lists the [WebSub](https://www.w3.org/TR/websub/) hubs of a show.
Repeated addresses are dropped. The feed only announces them. The module sends
nothing to a hub, so after a deployment something else has to notify it.

## Preview

The feeds of `serve` and of a `--preview` build differ from production:

- Drafts, scheduled and expired episodes are included.
- An episode without a GUID has no `guid` element.
- Podcasting 2.0 tags are the same, for the episodes that are included. Only
  `serve` also writes those whose `local` files have no
  [`https` address](podcasting2.md#requirements-and-recommendations).
- `itunes:block` is `Yes`, and hubs are left out.

In `serve`, links and the addresses of `local` files point to the preview
server, also for files with a `legacyURL`. `s3` files keep their public
address. A `--preview` build uses the same base URL and addresses as
production.

`serve` shows the feed as it was at the start. Restart it after edits.

## RSS and directories

A successful build gives a feed. It does not mean that a directory accepts it.

| Required by | What |
|---|---|
| RSS | `title`, `link` and `description` of the channel; a title or a description of an item; `url`, `length` and `type` of an enclosure. |
| This module | Title and `id` of a show; title, `id`, `date`, `audio` and, in production, `guid` of an episode. |

### Apple Podcasts

This summarizes Apple's [tag reference](https://help.apple.com/itc/podcasts_connect/en.lproj/itcb54353390.html)
and [feed requirements](https://podcasters.apple.com/support/823-podcast-requirements),
as read in December 2026. Apple rejects a feed that lacks a required tag, but
the module does not: other apps and directories may not need it. The last column
says what you have to add.

| Channel tag | For Apple | In this module |
|---|---|---|
| `title`, `description` | required | Always written. |
| `language` | required, a value of ISO 639 | Always written. Check [`feedLanguage`](authoring.md#show-podcast-in-the-shows-_indexmd). |
| `itunes:image` | required | Set `artwork`. |
| `itunes:category` | required | Set `categories`. |
| `itunes:explicit` | required | Set `explicit` of the show to `true` or `false`. If it is not stated, the tag is left out. |
| `link` | recommended | Always written. |
| `itunes:author` | recommended | Set `author`. |
| `itunes:type` | situational, required for a serial show | Always written. |
| `copyright` | situational | Set `copyright`. |
| `itunes:block` | situational | Only in a preview. |
| `itunes:title`, `itunes:new-feed-url`, `itunes:complete`, `generator` | situational | Not supported. |
| `itunes:applepodcastsverify` | situational | Not supported. Use a [`txt` record](podcasting2.md#funding-and-text-records) with the purpose `applepodcastsverify`. |

| Item tag | For Apple | In this module |
|---|---|---|
| `title`, `enclosure` | required | Always written. |
| `guid` | required, must never change | Always written in production. |
| `pubDate`, `link` | recommended | Always written. |
| `description` | recommended | Written if the page has content or a `description`. |
| `itunes:duration`, `itunes:image` | recommended | Set `duration` and `artwork`. |
| `itunes:explicit` | recommended | Taken from the show if the episode does not state it. |
| `itunes:episode` | situational, **mandatory for each episode of a serial show** | Set `episode`. The build does not check this. |
| `itunes:season`, `itunes:episodeType` | situational | Set `season`; the type is always written. |
| `podcast:chapters`, `podcast:transcript` | situational | Set [`chapters` and `transcripts`](chapters-transcripts.md). |
| `itunes:title`, `itunes:block` | situational | Not supported for items. |

The limits for text differ in size and in unit:

| Text | Limit |
|---|---|
| `description` of the channel | 4000 **bytes** in UTF-8. A Cyrillic letter takes two bytes, so this can be 2000 letters. |
| `description` of an item | 10,000 **characters** |
| Any tag without a limit of its own | 255 characters |

The text in the feed is HTML. Apple does not say whether it counts the tags, so
leave some room. A chapter list of `auto` is part of it. The build neither
measures nor truncates the text. For an item,
Apple names the HTML elements `p`, `ol`, `ul`, `li` and `a`.

Apple also requires:

- at least one episode;
- artwork as PNG or JPG in RGB, 1400 to 3000 pixels square, without
  transparency. The module also accepts `webp`;
- a unique address for each enclosure (duplicates are ignored);
- a server that answers `HEAD` and byte range requests;
- a feed without password protection;
- category names exactly as in
  [its list](https://podcasters.apple.com/support/1691-apple-podcasts-categories).

Apple's pages disagree about the number of categories. The tag reference says
that only the first category and subcategory are recognized. The
[page about categories](https://podcasters.apple.com/support/1691-apple-podcasts-categories)
describes a primary and a secondary category, each with its own subcategories.
Other directories may have limits of their own. The module writes every category
in the order of `categories`, so put the most relevant ones first.

Apple asks for ASCII file names and URLs, and shows the latest 2000 episodes.

The build checks none of these rules for Apple. Check the feed with the
validator of the directory.

### Address of the owner

The `email` of the `owner` is public in the feed. Leave it out if you do not
want that.

For the server, see [hosting](hosting.md#what-the-server-must-do).

## Checks

The build makes sure that:

- the text of every feed can be written, the GUID rules hold and no two episodes
  of a show share an audio address;
- the [Podcasting 2.0 tags](podcasting2.md#requirements-and-recommendations) have
  valid values;
- chapters and transcripts [pass their checks](chapters-transcripts.md#checks);
- the feed path does not conflict with [other output](authoring.md#route-conflicts);
- the file at the feed path is exactly the prepared feed. Another file there is
  an error and is not overwritten;
- what the published feed says agrees with the catalog and the inventory, see
  [below](#published-feeds);
- no other output file is a feed that this module has written, such as the feed
  of a removed show or a copy at an old address, also if an earlier version of
  this module wrote it. Podcast feeds from your own
  templates are allowed.

`prepare` also writes `feeds.json` with the profile and the digests of the feeds,
the catalog and the inventory. `copy-media` and `verify` first compare the
prepared files with it. They stop if one is missing, damaged, exchanged or from
another profile or run, and `copy-media` then publishes nothing. This finds
mistakes, not a manipulation that also changes `feeds.json`. If these commands
run as separate jobs, pass on the whole directory `build/podcasts/<profile>`.

`verify` compares with the prepared copy and checks what the published feed
says. It does not make the feed again, so run `prepare` after
[any change](../README.md#commands).

### Published feeds

A mistake in the writer of the feeds would be in the prepared copy too. So
`build` and `verify` also check the published XML against the catalog and the
inventory, with separate code. A file that differs from the prepared feed is
only reported as such.

| Part | Checked |
|---|---|
| Document | Well-formed RSS 2.0 with one channel. Only the elements and attributes that the module writes, each at its place and no more often than allowed. |
| Channel | Title, link, language, copyright, author, owner, type, explicit flag, artwork, categories, show GUID, medium, the link to the feed itself and the hubs. `itunes:block` in a preview only. A description that is not blank. |
| Items | One for each episode and no other, newest first. |
| Item | Title, link, date, GUID and `isPermaLink`, type, season, episode, duration, explicit flag, artwork, chapters and transcripts. `description` and `content:encoded` are both absent, or equal and not blank. |
| Enclosure | Address, length and type. No two items of a show share an address. |

A report names the show or episode and the field. Positions start at 1, and
values are never shown:

```
episode "mixing" of show "example-show": item[1].enclosure.length: differs from the inventory
```

At most 10 problems are listed for a feed. One more line counts the others.

The check does not compare:

- the values of people and roles, license, locked, trailers, funding, text
  records, update frequency and the discussion protocol and root URI. Only
  their place and their attribute names are checked;
- the text itself, only its two copies with each other;
- the rules of directories;
- anything on the network, such as whether links, enclosures and hubs answer;
- the feed with an earlier one, or with the feed of another platform.

## Limitations

- Not all [Podcasting 2.0 tags](podcasting2.md#not-supported) are supported.
- There is no `lastBuildDate`.
- There is no paging: one file has all episodes.
- The text of an item is stored twice, in `description` and `content:encoded`.
- Nothing is delivered to WebSub hubs.
