# Hosting

`build` writes a complete site to `build/podcasts/production/public`: pages,
[feeds](feeds.md) and every selected `local` media file. Copy that directory to
any static web server. It needs no application server, database, object storage
or link to the source files, and works after it has been moved.

In the commands below, `podcasts` stands for
`go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts`.

## Local media only

This is the default. Import the module, set the base URL and put the files in
`media/`. No `params.podcasts.media` section is needed:

```toml
baseURL = "https://podcast.example.org/show/"
title = "My podcast"

[[module.imports]]
path = "git.skobk.in/skobkin/hugo-podcasts"
```

An episode with `audio: pilot.mp3` publishes `media/pilot.mp3` as
`https://podcast.example.org/show/pilot.mp3`. Another output path needs a
[`destination`](assets.md#forms).

`exampleLocalSite` is a complete site of this kind with audio, chapters,
transcripts and images. It uses no storage settings, credentials or network. In
this checkout, `make serve-local` previews it.

## Local and S3 media together

Choose a default and override it per asset, in either direction:

```toml
[params.podcasts.media]
mode = "local"

[params.podcasts.media.s3]
publicBaseURL = "https://media.example.org/"
prefix = "shows/"
```

```yaml
audio:
  source: my-show/pilot.mp3
  mode: s3
transcripts:
  - source: texts/pilot.en.srt   # local, the default
    language: en
```

`build` puts only the `local` files into the site. It does not upload the `s3`
files or check that they are online. [Publish them to S3](s3.md) after the build
and before the deployment. `exampleSite` is a site of this kind.

## Preview with media

```sh
podcasts serve
```

The preview server sends local media straight from the media directory, with
byte ranges, so players can seek. It copies nothing. Only files that the preview
refers to are available, including those of drafts and scheduled or expired
episodes. Links to `s3` files still lead to their public address.

An edited media file is available at once. The server sends it without `ETag` and
`Last-Modified` and forbids caching, so a browser never shows an old version and
loads media again for each page. Reload the page if a player was in the middle of
the file.

| To | Use |
|---|---|
| use another port | `--port 8080` |
| open the site from another computer | `--bind 192.0.2.10`, or `--bind 0.0.0.0 --base-url http://my-computer:1313/` |
| preview behind a proxy or under another path | `--base-url` with the address that the browser uses |

There is no access control. Anyone who can reach the address sees drafts and
their media.

The preview server also serves the feeds, which
[differ from production](feeds.md#preview).

A local file with a `legacyURL` is linked at its preview address, because the old
address belongs to the production site.

## Deployment

```sh
podcasts build && rsync -r --checksum --delete build/podcasts/production/public/ host:/srv/podcast/show/
```

The `public` directory holds what belongs below the path of the base URL. With
`https://podcast.example.org/show/`, it is the `show` directory of the server.

- Deploy only after `build` has succeeded, and only the `public` directory.
- Build with the base URL of the real site (`--base-url` or the configuration).
  Pages and feeds contain absolute URLs, so a site built for one address
  does not work completely at another.
- With `s3` files, deploy only if the [upload](s3.md#ci) of this build has
  succeeded too.
- Upload new media before the pages and feeds that refer to it, or switch
  directories at once, if your tool allows it.
- After the deployment, notify your [WebSub hubs](feeds.md#hubs), if you have
  any. The module does not do this.
- Unchanged media files keep their modification time between builds in the same
  checkout. A new checkout gives every file a new one, so compare checksums, as
  above. This reads all files on both sides.

## CI

A command that fails exits with a status other than 0. With `set -eu` the script
stops there, so nothing is deployed. These scripts work with any CI system. Run
them in the site directory of a site that [uses the
module](../README.md#use-in-your-site), with Go and `hugo` on `PATH`.

A new runner has no modules, and the helper runs Hugo offline. So a job needs
network access before its first `podcasts` or `hugo` command, or a restored
cache: `go mod download` gets the Go modules of the helper, and `hugo config`
fills Hugo's own module cache.

### One job

```sh
#!/bin/sh
set -eu
go mod download
hugo config >/dev/null

go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts build
rsync -r --checksum --delete build/podcasts/production/public/ host:/srv/podcast/show/
```

`build` checks the result itself. If it fails, the previous `public` stays as it
was.

### Separate jobs

The first job renders:

```sh
#!/bin/sh
set -eu
podcasts() { go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts "$@"; }
go mod download
hugo config >/dev/null

podcasts prepare
hugo --cleanDestinationDir --destination rendered
podcasts copy-media --output rendered
```

The second job checks and deploys:

```sh
#!/bin/sh
set -eu
podcasts() { go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts "$@"; }
go mod download

podcasts verify --output rendered
rsync -r --checksum --delete rendered/ host:/srv/podcast/show/
```

Pass on to the second job:

- the same checkout, with the same version of the helper;
- the whole `build/podcasts/production` directory;
- the rendered directory, here `rendered`;
- the media root. `verify` reads the media again.

`verify` needs neither Hugo nor a network. `go run` needs the Go modules, which
`go mod download` gets. Or build the command once with `go build` and pass the
program on.

Flags must agree. Give every `podcasts` command the same `--preview` and
`--media-root`. If `prepare` gets `--base-url`, `--clock` or `--environment`, give
`hugo` the same `--baseURL`, `--clock` or `--environment`. Without a fixed time,
`hugo` fails if a scheduled episode became due after `prepare`; then run the job
again.

For a [preview](feeds.md#preview), `hugo` must be told the profile and which
pages to include. `build` does this itself:

```sh
#!/bin/sh
set -eu
podcasts() { go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts "$@"; }
go mod download
hugo config >/dev/null

podcasts prepare --preview
HUGO_PARAMS_PODCASTS_PROFILE=preview hugo --buildDrafts --buildFuture --buildExpired \
  --cleanDestinationDir --destination rendered-preview
podcasts copy-media --preview --output rendered-preview
podcasts verify --preview --output rendered-preview
```

Its files are in `build/podcasts/preview`. A preview contains drafts, so do not
deploy it to the public site.

### What else to check

The checks do not cover these:

- At a migration, compare the new feed with the old one: the same items with the
  same GUIDs. See [move an existing
  podcast](podcasting2.md#move-an-existing-podcast).
- Check the feed with the validators of the [directories](feeds.md#rss-and-directories).
- After the deployment, check that the live host does [what the server must
  do](#what-the-server-must-do).

## What the server must do

The build guarantees the files, their bytes and their paths. Everything in this
section depends on the server.

| Requirement | Reason |
|---|---|
| Serve files under their exact names, including letter case, spaces, `+`, `%` and non-ASCII characters | URLs in pages are percent-encoded once. |
| `GET` and `HEAD` with a correct `Content-Length` | Apps and directories check files this way before a download. |
| Byte ranges: `Accept-Ranges: bytes`, `206 Partial Content` and `Content-Range` | Without them players cannot seek or resume. [Apple Podcasts](https://podcasters.apple.com/support/823-podcast-requirements) requires them. |
| The media types below | Browsers and apps choose a player or parser by type. |
| No compression of audio | It saves nothing and can disable byte ranges. |

Python's `python3 -m http.server` does not support byte ranges. It is not
suitable for testing audio.

### Media types

The inventory has the right type of every file in `mimeType`. A static server
does not read it; it decides by extension. Check these:

| File | Type |
|---|---|
| `.mp3` | `audio/mpeg` |
| `.m4a` | `audio/mp4` |
| `.srt` | `application/x-subrip` |
| `.vtt` | `text/vtt` |
| transcript `.json` | `application/json` |
| transcript `.html` | `text/html` |
| chapters `.json` | `application/json+chapters` |
| `.jpg` and `.jpeg`, `.png`, `.webp` | `image/jpeg`, `image/png`, `image/webp` |
| feed `.xml` | `application/rss+xml` |

The text files must be UTF-8. State `charset=utf-8` for SRT and WebVTT, so that
a browser that opens one shows it right.

Chapter files and other JSON files have the same extension. To give chapters
their own type, keep them in one directory and set the type for it. Many servers
send `application/json`, which common apps accept, but this is up to the app.

Example for nginx, whose own list lacks `.srt` and `.vtt`. The site is below
`/show/`, chapters are in `chapters/`, feeds are named `feed.xml`, and the
output is in `/srv/podcast/show`. It also allows
[cross-origin access](#cross-origin-access):

```nginx
server {
    listen 80;
    root /srv/podcast;
    index index.html;
    add_header Access-Control-Allow-Origin "*";

    location /show/ {
        try_files $uri $uri/ =404;
    }
    location ~ ^/show/.+\.srt$ {
        types { }
        default_type "application/x-subrip; charset=utf-8";
    }
    location ~ ^/show/.+\.vtt$ {
        types { }
        default_type "text/vtt; charset=utf-8";
    }
    location ~ ^/show/chapters/.+\.json$ {
        types { }
        default_type application/json+chapters;
    }
    location ~ ^/show/.+\.(mp3|m4a)$ {
        expires 7d;
    }
    location ~ ^/show/(.+/)?feed\.xml$ {
        types { }
        default_type "application/rss+xml; charset=utf-8";
        expires 5m;
    }
}
```

### Cross-origin access

A browser gives a script the contents of a file from another origin only if the
response has `Access-Control-Allow-Origin` with the origin of the page, or `*`.
This concerns a web player that loads chapters JSON, WebVTT, SRT or a JSON
transcript: your own player if the files are on another host, such as S3 media,
and players and apps of others that run in a browser. A `<track>` element that
loads WebVTT from another origin needs the header too, and a `crossorigin`
attribute on the player element.

A plain link that a visitor opens or downloads needs no header, and neither do
apps that are not in a browser.

`*` is fine for public files. In the nginx example, one `add_header` line covers
the whole server. A `location` with an `add_header` of its own does not inherit
it, so repeat the line there. For S3 and R2, see the
[CORS rule](s3.md#public-address).

### Caching

File names do not contain a digest, so a replaced file keeps its address. Use a
limited lifetime with `ETag` or `Last-Modified`, not `immutable`. For a corrected
recording, a new `destination` avoids stale copies in caches, and a changed file
that apps have already downloaded is not downloaded again in any case.

A feed changes with every new episode. Give it a short lifetime, such as a few
minutes, with `ETag` or `Last-Modified`.

### Size limits

Audio is large, and hosts for static sites often limit files, sites and traffic.
Compare with the sizes in the inventory before you choose one. For example, in
December 2026:

- [Cloudflare Pages](https://developers.cloudflare.com/pages/platform/limits/)
  accepts files up to 25 MiB.
- [GitHub Pages](https://docs.github.com/en/pages/getting-started-with-github-pages/github-pages-limits)
  allows 1 GB per site and has a soft limit of 100 GB of traffic per month.

An hour of audio at 128 kbit/s has about 58 MB. If a host is too small for the
audio, publish only the audio with `mode: s3`.

## Legacy URLs

`legacyURL` keeps an old address as the enclosure address. The build does not
create anything there, and does not rewrite it. Make sure that it still works:

- **The old address is on this site.** The simplest solution is not to need a
  legacy URL: set `destination` to the old path. Otherwise configure the server
  to redirect or rewrite the old path to the public URL. For example, in nginx:
  `location = /show/audio/old-name.mp3 { return 301 /show/pilot.mp3; }`
- **The old address is on another host.** Keep that host running, or let it
  redirect to the public URL.

Podcast apps follow redirects. The target needs byte ranges and the right type
too. Hugo aliases are HTML pages and cannot redirect audio.

## Disk space and time

| Command | Space for local media | Media reads and writes |
|---|---|---|
| `prepare` | none | Reads every selected file once, including `s3`. |
| First `build` | One copy in `public` | Also reads and writes every local file once. |
| Later `build` | New and changed files only | Also reads every local file again, and the published copy of unchanged files. Writes only new and changed ones. |
| `copy-media` | One copy in the output | Reads every local file once, and the copy of those that are already there. Writes the others. |
| `verify` | none | Reads every selected file and every published copy once. |
| `serve` | none | Reads every selected file once at the start. |

- `production` and `preview` have separate copies.
- While a build runs, the previous site stays in place. Unchanged media files
  are hard links to the files of the previous site, so they need no more space.
  On file systems without hard links they are copied, and both sites need space
  for a moment. The source files are never linked.
- Files are always read completely. Size and modification time do not prove that
  a file is unchanged. An unchanged local file is read three times per build: for
  the inventory, in the previous site, and once more to notice a change since the
  inventory was made. Reading takes most of the time of a build with a large
  archive: at 500 MB/s, 100 GB take more than three minutes per pass.
- Files are processed one after another in small blocks. Memory use does not
  depend on their size.
- `make clean` or deleting `build/` frees the space. The next build is then a
  first build.

## Limitations

- The site is not uploaded. `s3` files need a
  [separate step](s3.md#limitations).
- If you run Hugo yourself, `--cleanDestinationDir` is required, and an
  interrupted `copy-media` can leave an incomplete file, which `verify` reports.
- Names with characters such as `:` or `?` cannot be written on Windows. Builds on
  Windows and macOS are untested.

See [architecture](architecture.md#limitations) for the complete list.
