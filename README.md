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
- Gives templates the resolved data, and checks the rendered site for files
  that must not be public.

It does **not** generate RSS feeds, provide an audio player, copy local media
files into the site or upload anything. A feed path is only reserved.

## Requirements

- Go 1.27 or later
- Hugo 0.173.0. In this checkout, `make setup` installs it into `.tools/bin`.

## Quick start

From this checkout:

```sh
make setup    # install the pinned Hugo; needs network access
make serve    # preview the example site
make example  # build the example site
make check    # run all checks
```

`make example` writes the site to
`exampleSite/build/podcasts/production/public`, and the inventory to
`exampleSite/build/podcasts/production/inventory.json`. `make clean` removes
`exampleSite/build`.

Builds and checks need no network after setup.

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
module's show and episode templates only define that block.

Build from the site directory, with `hugo` on `PATH` (or pass `--hugo`):

```sh
go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts build
```

The site is written to `build/podcasts/production/public`. Add the generated
files to `.gitignore`:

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
| `prepare` | Validate, then write `catalog.json` and `inventory.json` to `build/podcasts/<profile>/`. |
| `build` | `prepare`, render into `build/podcasts/<profile>/public`, verify. The previous output is replaced only if all steps succeed. |
| `verify` | Check a site that you rendered with `hugo` after `prepare`. |
| `serve` | Prepare a preview and run `hugo server`. |

| Flag | Meaning |
|---|---|
| `--site` | Site directory. Default: the current directory. |
| `--hugo` | Hugo executable. Default: `hugo`. |
| `--preview` | Include drafts, scheduled and expired content. Results go to the `preview` profile. |
| `--base-url` | Override the configured base URL. |
| `--environment` | Hugo environment. Default: `development` for `serve`, otherwise `production`. |
| `--clock` | Build as if it were this RFC 3339 time. |
| `--media-root` | Read media from this directory, relative to the current directory. |
| `--output` | `verify` only: the rendered site, relative to the current directory. Default: `public` in the site directory. |
| `--port` | `serve` only. Default: 1313. |

Commands that write the same profile wait for each other. `serve` has its own
data and can run next to a build.

`serve` prepares the data once. After you change a podcast page, data file or
media file, restart it. It warns about changed or new podcast pages.

## Documentation

- [Authoring](docs/authoring.md): content, fields and identity
- [Assets](docs/assets.md): media paths, URLs and the inventory
- [Architecture](docs/architecture.md): how it works, decisions and limits

## License

MIT, see [LICENSE](LICENSE).
