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
- Copies the selected local media into the site, so that any static web server can
  host it, and checks the result for missing, changed and private files.
- Uploads the S3 files to AWS S3 or a compatible service, with a separate tool.
- Previews the site together with its local media.

It does **not** generate RSS feeds or provide an audio player. A feed path is
only reserved. It does not deploy the site.

## Requirements

- Go 1.27 or later
- Hugo 0.173.0. In this checkout, `make setup` installs it into `.tools/bin`.

## Quick start

From this checkout:

```sh
make setup        # install the pinned Hugo; needs network access
make serve        # preview the example site
make serve-local  # preview the site without any S3 settings
make example      # build both example sites
make check        # run all checks
make test-s3      # test uploads against a local S3 service; needs Docker
```

| Site | Shows |
|---|---|
| `exampleLocalSite` | The smallest configuration. The site hosts all of its media itself. |
| `exampleSite` | Two shows, two languages, drafts, and audio in S3 next to local files. |

`make example` writes each site to `build/podcasts/production/public` in its
directory, and the inventory next to `public`. `make clean` removes both `build`
directories.

Builds and checks need no network after setup. `make test-large` is not part of
`make check`. It tests a 5 GiB file and needs about 10 GB below `TMPDIR`.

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

The complete site, including local media, is written to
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
| `prepare` | Validate, then write `catalog.json` and `inventory.json` to `build/podcasts/<profile>/`. |
| `build` | `prepare`, render into `build/podcasts/<profile>/public`, add local media, verify. The previous output is replaced only if all steps succeed. |
| `copy-media` | Add local media to a site that you rendered with `hugo` after `prepare`. |
| `verify` | Check such a site. |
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
served at once, but pages show its old size and digest until a restart.

`build` is the recommended way. If you must run Hugo yourself, use this order:

```sh
podcasts prepare
hugo --cleanDestinationDir
podcasts copy-media
podcasts verify
```

Here `podcasts` stands for the `go run` command above. `--cleanDestinationDir` is
required: without it, removed or renamed media of an earlier run stay public, and
`verify` cannot always tell them from your own files.

## Files in S3

If the site has `s3` files, upload them between the build and the deployment:

```sh
go run git.skobk.in/skobkin/hugo-podcasts/publish-s3@VERSION upload --bucket my-media
```

See [publishing to S3](docs/s3.md).

## Documentation

- [Authoring](docs/authoring.md): content, fields and identity
- [Assets](docs/assets.md): media paths, URLs and the inventory
- [Publishing to S3](docs/s3.md): upload, AWS, R2, permissions, recovery
- [Hosting](docs/hosting.md): local and S3 media, preview, deployment, server
  requirements, disk space
- [Architecture](docs/architecture.md): how it works, decisions and limits

## License

MIT, see [LICENSE](LICENSE).
