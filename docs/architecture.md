# Architecture

## Flow

Hugo parses the content; one Go helper validates and resolves it; templates
only look up the results. So there is one parser and one place that builds
URLs.

1. **Catalog pass.** The helper runs Hugo with an extra output format on the
   home page, set through environment variables for this run only. It writes
   the parsed pages and podcast data to a temporary directory.
2. **Resolve.** The helper validates the data, applies defaults and ordering,
   claims output paths and reads media files for size and digest. It then reads
   the chapters and transcripts again, compares them with those digests and
   [checks them](chapters-transcripts.md#checks) for each episode. It writes
   `catalog.json` and `inventory.json`.
3. **Feeds.** For a site with shows, a second short Hugo run renders the content
   of the podcast pages with the output format `podcasttexts`. Its other output
   is thrown away. The helper writes the [feeds](feeds.md) from these texts, the
   catalog and the inventory, and then `feeds.json` with their
   digests.
4. **Render.** An ordinary Hugo run. Module partials read the catalog and the
   inventory.
5. **Publish.** The helper adds the feeds and the local assets of the inventory
   to the output.
6. **Verify.** The helper checks the complete output, including
   [what each feed says](feeds.md#published-feeds).
7. **Install.** The helper moves the results into place.

`prepare` ends after step 3.

[Publishing to S3](s3.md) is a separate step after these. It takes the assets with
mode `s3` from the inventory: sources, object keys, media types and digests. It
does not depend on rendering.

## Packages

| Path | Contents |
|---|---|
| `cmd/podcasts` | Command line |
| `internal/build` | Hugo runs, file output, local media, verification, preview server |
| `internal/content` | Authoring format, validation, catalog |
| `internal/inventory` | Asset resolution |
| `internal/feed` | RSS documents, XML and GUID rules, absolute addresses in text |
| `internal/feedcheck` | Check of published feeds against catalog and inventory; uses nothing of `internal/feed` |
| `internal/media` | Path rules, URLs, media types, digests |
| `internal/tracks` | Parsing and checks of chapters and transcripts; opens no files |
| `internal/routes` | Output path conflicts |
| `internal/fixtures` | Generator of the example media |
| `publish-s3` | S3 upload tool, a separate module |
| `publish-s3/internal/artifact` | Inventory validation and verified reading of sources |
| `publish-s3/internal/bucket` | S3 requests, object comparison, write check |
| `publish-s3/internal/publish` | Order of work, cache rule, report |
| `publish-s3/internal/fakes3` | S3 server with fault injection, for tests |
| `layouts` | Catalog and feed text templates, lookup partials, templates of the [pages](pages.md) |
| `assets` | Style sheet and script of the pages |

Templates use `podcasts/show.html` and `podcasts/episode.html` (context: page)
and `podcasts/asset.html` (context: asset reference).

`contributors` in the catalog repeats all credits by person. The helper builds it
in one pass, so the credits index does not search the catalog for every person.
`creditsIndex` has the addresses of the index pages.

A show has `archive`, `links` and `follow` for its other pages, each with
`primaryLanguage` and `pages` like `creditsIndex`, and `fediverse` with `handle`
and `profile`. Absent ones are omitted. `pages` has an entry with `show` and
`digest` for each of these pages.

## Generated files

In `build/podcasts/<production|preview>/`: `catalog.json`, `inventory.json`,
`feeds.json`, `feeds/<show ID>.xml` for a site with shows and, after `build`,
`public/`. The helper never changes authored files.

`feeds.json` holds the profile and the SHA-256 digests of the catalog, the
inventory and every feed. `copy-media`, `verify`, `build` and `serve` compare
the files with it first and accept all or none. An ordinary `hugo` run does not. The S3 publisher does not need it: it validates the
inventory on its own.

A run holds a lock on `build/podcasts/<profile>.lock`, which the operating
system releases if the process dies. It works in `run-*` below the profile and
passes that path to the templates as `params.podcasts.dataDir`. After success it
renames `public` to `public.previous`, moves the new `public`, feeds,
`feeds.json`, catalog and inventory into place, and removes `public.previous`. If a step fails, the
old `public` is put back. The next run removes or restores what a killed run has
left.

`serve` uses `build/podcasts/serve-<port>/` with its own lock, so builds do not
disturb it. The helper listens on the public port. It answers requests for
selected local assets from the media root and passes all others to `hugo server`
on a free port of the loopback interface. It also serves the feeds. Hugo's own
`.hugo_build.lock` protects the shared `resources` directory.

## Local media

Hugo never sees the media files. After rendering, the helper goes through the
local assets in the inventory:

- Reads are confined to the media root and writes to the output directory
  (`os.Root`), also through symbolic links.
- It only creates files. It never opens an existing one for writing.
- It compares every source with the inventory, also if the output needs no copy.
  Unless the size already differs, it reads the complete file. A source that is
  missing or has changed fails the build, even if its size and modification time
  are the same.
- If the previous `public` has a file of the right size at the same destination,
  with the permissions of a new file, the helper hard-links it into the new output
  and hashes it. If the digest is wrong or the file system has no hard links, it
  copies the source instead.
- Otherwise it copies the source and hashes the bytes on the way.

So a new file is read twice (inventory, copy) and written once. An unchanged file
is read three times (inventory, previous copy, source again) and not written. The
third read is the price for noticing every change.

Sources must be regular files. The helper checks this before and after it opens
one, and opens without waiting, so a named pipe is an error and does not block.

The preview sends media without `ETag` and `Last-Modified` and with
`Cache-Control: no-store`. The author may replace a file at any time, and only
its complete contents could prove that it is the same. So no `ETag` or date that a
client has kept matches: it gets the current bytes, and with `If-Range` always the
complete file. Plain
range requests read only the range. Browsers do not keep preview media; they
fetch it again from this computer.

## Output path conflicts

There are two checks:

- **Before rendering**, from the catalog: pages, aliases, feeds, local assets and
  static files. Messages name both owners.
- **After rendering**, from the files Hugo has written. This covers files bundled
  with pages, processed resources and pages that Hugo does not list. Hugo's
  rules for their paths depend on languages, `uglyURLs` and front matter, and
  templates cannot ask for a path without publishing the file.

Hugo normally copies static files while it renders, so either file may win if
both have one path. The helper uses `--cleanDestinationDir`, with which Hugo
0.173.0 copies static files first. A static file that differs after rendering has
been overwritten. A test checks this order.

A feed is written after rendering, and only if nothing is at its path. A file
that is there with other bytes is an error and stays as it is.

## Offline

The helper runs Hugo with `HUGO_MODULE_PROXY=off`, so Hugo downloads no modules
during a build. Fetch dependencies during setup. Hugo keeps its own module cache
and needs every module in `go.mod` there, including those that only the helper
uses. Any Hugo command with network access fills it, for example `hugo config`.

The only dependency of the main module is `golang.org/x/text` (BSD 3-Clause), for
Unicode normalization. The `publish-s3` module also needs the AWS SDK for Go v2
(Apache-2.0).

## Decisions

| Decision | Reason |
|---|---|
| Hugo is the only content parser | A second parser would disagree on front matter and URLs. |
| Catalog through a temporary output format | Sites need no configuration, and it is never published. |
| Templates only look up JSON | URLs and inheritance are computed once. |
| Feeds written by the helper, not by a Hugo template | A foreign file cannot win silently, the output can be compared exactly, and XML and GUID rules are tested without Hugo. |
| Published feeds checked by code of their own | Comparing bytes cannot notice a mistake of the writer. |
| That check reads the catalog and the inventory, not the prepared feed | The prepared feed comes from the writer too. |
| It allows only the elements that the module writes | A misplaced or misspelled element must not pass. |
| Feed texts rendered by Hugo | Shortcodes and render hooks work. |
| Chapters and transcripts published unchanged | One file serves page, feed and players, and its digest stays true. |
| Own parsers for them | Only structure and times are needed, without new dependencies. |
| No search for timestamps in texts | A guess would duplicate or damage what the author wrote. |
| Own small HTML scanner, not `golang.org/x/net` | Hugo would download seven modules for every site. |
| Strict decoding | A misspelled field must not be ignored silently. |
| Podcast fields under one `podcast` map | No collision with `type`, `url` or `layout`. |
| Credits index selected by a page type | The site owns the path, title and text, and other pages called `credits` are not affected. |
| Other pages of a show are selected by page types | As for the credits index. The content tree says which show they belong to, as for episodes. |
| Archive, links and follow pages are content of the site, selected by type | The module creates no pages; the site decides which exist and where. |
| No language fallback for them | The show page already has the same content in every language. |
| A plain `description` when there is no body | Imported text can be published without being trusted. |
| The browser's audio element, and only one | It works without scripts, and the player takes it over. |
| The player reads its state from that element | Other scripts can use the element directly, and nothing gets out of step. |
| Its controls are in a `<template>` | Without the script the page has no dead buttons, and Hugo translates and escapes them. |
| The compact view is the same controls in another place | Focus, position and settings stay, and no control exists twice. |
| Start position in a script of its own | It works with the browser's control too, and a mistake in it leaves the player alone. |
| Only the position is saved, under the IDs of show and episode | Renaming and translating keep it, and nothing else about the listener is stored. |
| A link to a time wins over the saved position, but replaces it only after listening | Opening a shared link must not lose the place. |
| Style and script of the player in files of their own | Other pages do not load them, and a site's copy of `podcasts.css` still works. |
| Style and script added by a partial that the site calls | The module does not change the site's `<head>`. |
| No inline styles or scripts | A strict Content Security Policy works. |
| No iTunes number for season or episode 0 | Apple asks for a non-zero integer; the podcast namespace takes 0. |
| IDs and GUIDs are authored | Renaming must not change identity. |
| Digests of front matter, settings and data in the catalog | Rendering with outdated data fails (`serve` warns). |
| License tags only where they hold for everything | A channel tag would also cover an episode that has opted out, and no tag can state exceptions. |
| No show GUID from the feed address | It would change with the address, or hide that the podcast already has one. |
| Own check of output paths | Hugo's duplicate warning does not cover static files. |
| Commands on one profile run one after another | The catalog, inventory and feeds belong together. |
| No inventory without a complete run | A script can tell a finished build from a broken one. |
| Media copied by the helper, not by Hugo | Hugo would need a mount per file, and its server holds static files in memory. |
| Unchanged media linked from the previous output | Otherwise old and new site together need twice the space of an archive. |
| Contents always hashed | Size and modification time do not prove that a file is unchanged. |
| No cache validators in the preview | They would be wrong after some edits, or need a complete read per request. |
| Preview serves media itself | A copy or link in Hugo's output would cost space or let Hugo write to the source. |
| `+` encoded as `%2B` | S3-compatible services may read `+` as a space. |
| S3 upload in a separate module | Hugo downloads every module in a site's `go.mod`, so local-only sites would need the AWS SDK. |
| Objects are only created, with `If-None-Match: *` | A published address must not change its contents, also with two publishers. |
| Object equality by a digest in metadata | ETags, size and time do not prove equal contents. |
| Published paths are NFC, sources are not changed | Names that look the same must not be two files or keys, but a file must be found under its own name. |

## Limitations

- The site itself is not uploaded.
- The checks of chapters and transcripts are about structure and times only. HTML
  transcripts are not checked.
- Feeds have their own [limitations](feeds.md#limitations).
- If you run Hugo yourself, it does not notice that feed texts are out of date
  after changes of shortcodes, render hooks or other templates. See
  [commands](../README.md#commands).
- A shortcode or render hook that depends on the current output format or on
  `hugo.IsServer` sees the run for the feed texts, not the page or the server.
- S3 publishing has its own [limitations](s3.md#limitations).
- Languages cannot have different base URLs or podcast settings.
- `uglyURLs` cannot be combined with `defaultContentLanguageInSubdir`: Hugo
  0.173.0 itself then writes the default home page twice.
- Pages with `build.list: never` are not listed by Hugo, so they cannot be
  podcast pages.
- The home page must keep its configured outputs: `outputs` in its front matter
  or in a language's configuration, or disabling the home page, hides the
  catalog, and `prepare` fails.
- Conflicts that are found after rendering are reported without the name of the
  bundled file or resource. `prepare` and `serve` do not find them. If you run
  Hugo yourself, `verify` finds those with podcast pages, feeds and local assets,
  but not a static file that was overwritten.
- A file written over a static file with the same bytes is not reported.
- `public` cannot be replaced atomically. It is missing for a moment, so do not
  let a web server read it directly. If the process is killed in that moment, it
  is missing until the next `prepare` or `build` restores it. Files are not
  flushed to disk, so a power failure can lose recent results.
- On Windows, replacing `public` fails while another program has a file in it
  open; the old site then stays. Windows and macOS are untested.
- Locks work between processes on one computer, not reliably on network drives.
  The helper does not compile for Solaris and AIX, where Go does not offer them.
- `hugo` and `hugo server` that you start yourself do not take the helper's lock.
- Hugo's `versions` and `roles` dimensions are untested.
- Letter case is compared with Unicode simple folding, without locale rules.
  A difference only by case or Unicode form is rejected only if a podcast page,
  feed or asset is involved.
- Each `prepare` copies the static files once to learn their output paths, or
  twice if a home page has bundled files, and once more for a site with shows.
  Keep large media in the media root, not in `static`.
- `serve` prepares data once and does not run `verify`.
- `build` and `copy-media` compare each source with the inventory once, when they
  publish it. A change after that belongs to the next build. The published file
  always matches the inventory.
- In the preview, a player that has loaded a part of a file before it was replaced
  can go on with the new one. Reload the page after an edit.
- If `copy-media` is killed, it can leave an incomplete file in the output, which
  the next `copy-media` and `verify` report. Delete that file and run it again.
  `build` does not have this problem.
- Some characters that are valid in a destination, such as `:` or `?`, are not
  valid in Windows file names. Building a site with such local files there is
  untested.
- Media files are copied and hashed one after another.

## Add a field

1. Add it to `showFields` or `episodeFields` in `internal/content/source.go`.
   Decoding is strict, so an undeclared field is an error.
2. Add it to `Show` or `Episode` in `internal/content/catalog.go`.
3. Copy, default and validate it in `internal/content/resolve.go`. For a media
   file, use the `asset` method so that it enters the inventory.
4. Use it in a template.
5. If it belongs in the feed, add the element to `internal/feed/format.go` and
   fill it in `internal/feed/feed.go`. For the podcast namespace, the rules are
   in `internal/content/namespace.go` and the output in
   `internal/feed/namespace.go`.
6. If it is in the feed, extend `internal/feedcheck`, or every build of a site
   that uses the field fails: allow the element in `format.go`, and compare its
   value in `check.go` or `items.go`. Write names and formats out again; do not
   take them from `internal/feed`.
7. Document it in [authoring](authoring.md), and in [feeds](feeds.md) or
   [Podcasting 2.0 tags](podcasting2.md) if it is in the feed, and add tests.

A new XML namespace changes how a feed starts. Add the previous start to
`prologues` in `internal/feed/feed.go`, or `verify` no longer recognizes old
feeds. Add the namespace to `internal/feedcheck/parse.go` too.

Increase `CatalogVersion` if the change breaks readers of the catalog.
