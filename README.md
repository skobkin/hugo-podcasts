# hugo-podcasts

A Hugo module for sites that publish one or more podcasts, with a small build
helper written in Go.

## What it does

- Defines front matter and data files for shows, episodes, people, licenses and
  media files.
- Validates them and reports problems with the file and field to change.
- Detects output paths that two pages, aliases, static files, feeds or media
  files would both claim.
- Resolves every media file to a public URL, size, media type and SHA-256
  digest, and writes a JSON inventory.
- Gives templates the resolved data.
- Renders [pages](docs/pages.md) for shows and episodes, and optional archive,
  links and follow pages, which work without scripts.
- Adds a [player](docs/player.md) for long episodes to the browser's audio
  element, with a compact view while the listener reads, links to a time and the
  position where the listener stopped.
- Lists everyone who is credited on an optional [credits
  index](docs/authoring.md#list-all-contributors), with links to their shows and
  episodes.
- Writes a podcast RSS [feed](docs/feeds.md) for every show, with optional
  [Podcasting 2.0 tags](docs/podcasting2.md).
- Checks [chapters and transcripts](docs/chapters-transcripts.md), refers to them
  in the feeds and can list the chapters in the text of an item.
- Copies the selected local media into the site, so that any static web server can
  host it, and checks the result for missing, changed and private files.
- Checks that the published feeds [agree with the
  content](docs/feeds.md#published-feeds) and media, so that
  [CI](docs/hosting.md#ci) can deploy only what passed.
- Uploads the S3 files to AWS S3 or a compatible service, with a separate tool.
- Previews the site together with its local media.

It does **not** deploy the site or notify WebSub hubs.

## Requirements

- Go 1.27 or later
- Hugo 0.173.0. In this checkout, `make setup` installs it into `.tools/bin`.

## Quick start

From this checkout:

```sh
make setup        # install the pinned Hugo; needs network access
make setup-main   # the same without the S3 publisher
make serve        # preview the example site
make serve-local  # preview the site without any S3 settings
make example      # build both example sites
make check        # run all checks, as CI does
make check-main   # run the checks without the S3 publisher
make test-s3      # test uploads against a local S3 service; needs Docker
make test-browser # test the player in Chromium and Firefox; needs Docker
```

| Site | Shows |
|---|---|
| `exampleLocalSite` | The smallest configuration. The site hosts all of its media itself. |
| `exampleSite` | Two shows, two languages, drafts, and audio in S3 next to local files. |

The workflow in `.woodpecker/check.yaml` runs `make setup` and `make check` for
pull requests and pushes to `master`. This covers `publish-s3`, both with this
checkout and with the version of this module that its `go.mod` requires. A
workflow in a repository runs only if the forge has a Woodpecker server with the
repository enabled.

`make example` writes each site to `build/podcasts/production/public` in its
directory, and the inventory and feed copies next to `public`. `make clean`
removes both `build` directories.

Builds and checks need no network after setup. `make test-large` is not part of
`make check`. It tests files above 4 GiB and needs about 10 GB below `TMPDIR`.
`make test-s3` and [`make test-browser`](docs/player.md#test-it-in-browsers) are
not part of it either.

## Use in your site

The site must be a Hugo module (`hugo mod init example.org/my-site`). Import
this module in `hugo.toml`:

```toml
[[module.imports]]
path = "git.skobk.in/skobkin/hugo-podcasts"
```

Then add the requirement, including what the helper needs:

```sh
go get git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts
```

To use a local checkout instead, add this to the site's `go.mod` and adjust the
path:

```
require git.skobk.in/skobkin/hugo-podcasts v0.0.0-00010101000000-000000000000

replace git.skobk.in/skobkin/hugo-podcasts => ../hugo-podcasts
```

Copy the lines for `golang.org/x/text` from this module's `go.sum` to yours. The
first Hugo command needs network access to download that module.

Your theme or site must provide `layouts/baseof.html` with a `main` block. The
module's templates only define that block. For their style, call
`{{ partial "podcasts/head.html" . }}` in `<head>`; see
[pages](docs/pages.md#minimal-integration).

Build from the site directory, with `hugo` on `PATH` (or pass `--hugo`):

```sh
go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts build
```

The complete site, including feeds and local media, is written to
`build/podcasts/production/public`. [Hosting](docs/hosting.md) explains how to
deploy it. Add the generated files to `.gitignore`:

```
build/
resources/
.hugo_build.lock
```

Running `hugo` alone fails on podcast pages until the helper has prepared the
data they need.

## Commands

```
podcasts <command> [flags]
```

| Command | What it does |
|---|---|
| `prepare` | Validate, then write `catalog.json`, `inventory.json`, the feeds and `feeds.json` to `build/podcasts/<profile>/`. |
| `build` | `prepare`, render into `build/podcasts/<profile>/public`, add feeds and local media, verify. The previous output is replaced only if all steps succeed. |
| `copy-media` | Add feeds and local media to a site that you rendered with `hugo` after `prepare`. |
| `verify` | Check such a site, including its feeds and media. |
| `serve` | Prepare a preview and serve it together with its local media. |

| Flag | Meaning |
|---|---|
| `--site` | Site directory. Default: the current directory. |
| `--hugo` | Hugo executable. Default: `hugo`. |
| `--preview` | Include drafts, scheduled and expired content. Results go to the `preview` profile. |
| `--base-url` | Override the configured base URL. |
| `--environment` | Hugo environment. Default: `development` for `serve`, otherwise `production`. |
| `--clock` | Build as if it were this RFC 3339 time. |
| `--media-root` | Read media from this directory, relative to the current directory. |
| `--output` | `copy-media` and `verify` only: the rendered site, relative to the current directory. Default: `public` in the site directory. |
| `--port` | `serve` only. Default: 1313. |
| `--bind` | `serve` only: the address to listen on. Default: 127.0.0.1, which only this computer can reach. |

Commands that write the same profile wait for each other. `serve` has its own
data and can run next to a build.

`serve` prepares the data once. After you change a podcast page or data file,
restart it. It warns about changed or new podcast pages. A changed media file is
served at once, but pages and feeds show its old size, and pages its old digest,
until a restart. Chapters and transcripts are also checked, and the chapter list
of a feed made, only at the start.

`build` is the recommended way. If you must run Hugo yourself, use this order:

```sh
podcasts prepare
hugo --cleanDestinationDir
podcasts copy-media
podcasts verify
```

Run `prepare` again after **any** change of content, templates, data or
configuration. The feeds are made by `prepare`. `hugo` itself notices only
changed front matter, page text and podcast settings and data. It does not
notice changed shortcodes, render hooks or other templates that the text uses.

Here `podcasts` stands for the `go run` command above. `--cleanDestinationDir` is
required: without it, removed or renamed media and feeds of an earlier run stay public.
`verify` reports old feeds, but cannot always tell old media from your own files.

## Files in S3

If the site has `s3` files, upload them between the build and the deployment:

```sh
go run git.skobk.in/skobkin/hugo-podcasts/publish-s3@VERSION upload --bucket my-media
```

See [publishing to S3](docs/s3.md).

## Documentation

- [Authoring](docs/authoring.md): content, fields and identity
- [Pages](docs/pages.md): integration, optional pages, appearance, imported text,
  markup for scripts
- [Player](docs/player.md): controls, themes, scripts, browser tests
- [Assets](docs/assets.md): media paths, URLs and the inventory
- [Feeds](docs/feeds.md): RSS elements, text, GUIDs, directory requirements
- [Chapters and transcripts](docs/chapters-transcripts.md): files, checks,
  inline lists, captions, themes and players
- [Podcasting 2.0 tags](docs/podcasting2.md): people, trailers, licenses,
  funding, moving a podcast
- [Publishing to S3](docs/s3.md): upload, AWS, R2, permissions, recovery
- [Hosting](docs/hosting.md): local and S3 media, preview, deployment, server
  requirements, disk space
- [Architecture](docs/architecture.md): how it works, decisions and limits

## License

MIT, see [LICENSE](LICENSE).
