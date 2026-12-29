# Assets

An asset is one media file: audio, transcript, chapters or image.

## Forms

```yaml
audio: example-show/pilot.mp3          # source only
```

```yaml
audio:
  source: example-show/pilot.mp3       # required
  destination: episodes/pilot.mp3      # default: source
  mode: s3                             # default: params.podcasts.media.mode
  legacyURL: https://site.example.org/radio/audio/old-name.mp3
```

```yaml
artwork:
  ref: bonus-cover                     # an entry in data/podcasts/assets
```

A shared entry is a map with `source`, `destination`, `mode` and `legacyURL`
(no string form). `ref` cannot be combined with other asset fields. Transcripts
are always maps, see [authoring](authoring.md#episode-podcast-in-an-episode-page).

## The five values

| Value | Meaning |
|---|---|
| Reference | Stable name of the asset in the catalog and inventory |
| Source | File path below the media root |
| Destination | Local output path, or raw object key in S3 |
| Public URL | Delivery address derived from the destination |
| Legacy URL | Optional old address to keep as the enclosure URL |

The reference comes from stable IDs, never from paths or slugs:

```
episode/<show>/<episode>/audio | artwork | banner | chapters
episode/<show>/<episode>/transcript/<language>.<format>
show/<show>/artwork | banner
show/<show>/trailer/<trailer>
person/<person>/avatar
shared/<ref>
```

`<trailer>` is the `id` of a [trailer](podcasting2.md#trailers) with audio of its
own, not its position. Other trailers can be added, removed or moved without any
effect on the reference. A trailer that refers to an episode uses the audio
reference of that episode.

Example, with site base `https://site.example.org/radio/`, S3 public base
`https://media.example.org/` and prefix `shows/`:

| Input or output | Value |
|---|---|
| Local transcript destination | `texts/one.srt` |
| Local transcript public URL | `https://site.example.org/radio/texts/one.srt` |
| Destination of the S3 audio | `sample/Part 1+2.mp3` |
| Raw object key | `shows/sample/Part 1+2.mp3` |
| Public audio URL | `https://media.example.org/shows/sample/Part%201%2B2.mp3` |
| Legacy URL | `https://site.example.org/radio/audio/old-name.mp3` |

A plus is written as `%2B` because S3-compatible services may read a bare `+`
in a URL path as a space.

If `legacyURL` is set, it is the **effective URL** (`effectiveUrl`), the one for
the enclosure. It never changes the destination. Renaming a page changes none
of these values.

## Modes

There are two modes, `local` (default) and `s3`. Set the site default in
`params.podcasts.media.mode` and override it per asset with `mode`, in either
direction. Cloudflare R2 uses `s3`. A legacy URL is not a third mode.

- `local`: the public URL is the site base URL, including its path, plus the
  destination.
- `s3`: the object key is the prefix plus the destination. The public URL is
  `publicBaseURL` plus the key.

| Setting (`params.podcasts.media.s3`) | Rules |
|---|---|
| `publicBaseURL` | Required if any asset is `s3`. `https`, no query, fragment or credentials. Not an R2 API endpoint (`*.r2.cloudflarestorage.com`). |
| `prefix` | Optional path. A trailing `/` makes no difference. No leading `/`. |

No bucket name, endpoint or credential belongs in the site configuration.

## Path rules

These apply to sources, destinations, the prefix, the media root and feed
paths. The Unicode rule differs, see below.

- Relative, with `/` as separator. Not empty, at most 1024 bytes, valid UTF-8.
- No empty, `.` or `..` segments, backslashes or control characters.
- No segment starts or ends with whitespace.
- Characters are literal. `%20` means those three characters.

### Unicode

The same visible name can consist of different characters: `é` is one character
in the composed form (NFC), and `e` plus an accent in the decomposed form (NFD).

| Path | Rule |
|---|---|
| Source, media root | Any form. It must match the name in the file system exactly. |
| Destination, by default | The source converted to NFC. |
| Destination, prefix or feed path that you write | Must be NFC. Other forms are an error, which shows the right spelling with escapes. |

So local output paths, object keys and their public URLs are always NFC. (A
feed next to its show page is in the directory that Hugo has made for the page,
spelled as Hugo spells it.) Combining characters without a composed form, such as a Cyrillic vowel with
a stress mark, are valid NFC. Two sources that differ only by form get the same
destination, which is a conflict; set another `destination` for one of them.

### Encoding

URLs are encoded exactly once, segment by segment: a space becomes `%20`, `#`
`%23`, `%` `%25`, `?` `%3F`, `+` `%2B`, and non-ASCII characters their UTF-8
bytes. Letter case is kept. Object keys are compared exactly. Local output
paths that differ only by letter case or Unicode form are a conflict.

The media root is opened as a confined directory: paths and symbolic links that
lead outside it fail.

## Legacy URLs

Write an old URL already escaped, exactly as it must appear:

```yaml
legacyURL: https://old.example.net/audio/Part%201%2B2.mp3
```

The catalog and the inventory keep it byte for byte, and
[feeds](feeds.md#enclosures) use that value. In HTML, Hugo may percent-encode
quotes and parentheses.

A legacy URL must be absolute, with `http` or `https`, and without credentials or
signature parameters such as `X-Amz-Signature`.

## Media types

The kind comes from the field that refers to the file, not from its name.

| Kind | Extension | MIME type |
|---|---|---|
| audio | `mp3` | `audio/mpeg` |
| audio | `m4a` | `audio/mp4` |
| transcript | `srt` | `application/x-subrip` |
| transcript | `vtt` | `text/vtt` |
| transcript | `json` | `application/json` |
| transcript | `html` | `text/html` |
| chapters | `json` | `application/json+chapters` |
| image | `jpg`, `jpeg` | `image/jpeg` |
| image | `png` | `image/png` |
| image | `webp` | `image/webp` |

A transcript's `format` field replaces its extension. Image contents must match
the type. Chapters and transcripts other than HTML are
[checked](chapters-transcripts.md#checks). Audio and HTML contents are not
inspected. Empty files are rejected.

`mimeType` is meant for both feed enclosures and the `Content-Type` of a stored
object.
None of these formats needs two different values.

## Inventory

`prepare` and `build` write it outside the site. [Publishing to S3](s3.md) reads
it to upload the `s3` files.

```sh
go run git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts prepare
cat build/podcasts/production/inventory.json
```

Top level:

| Field | Meaning |
|---|---|
| `schema` | `hugo-podcasts/inventory` |
| `version` | `1` |
| `profile` | `production` or `preview` |
| `digestAlgorithm` | `sha256` |
| `assets` | List ordered by `ref` |

Each asset:

| Field | Meaning |
|---|---|
| `ref` | Stable reference |
| `kind` | `audio`, `transcript`, `chapters`, `image` |
| `mode` | Effective mode, `local` or `s3` |
| `source` | Path below the media root |
| `destination` | Local output path, or object key including the prefix |
| `publicUrl` | Encoded delivery URL |
| `legacyUrl` | Present only if set |
| `effectiveUrl` | `legacyUrl`, otherwise `publicUrl` |
| `mimeType` | Media type |
| `size` | Bytes, computed from the file |
| `digest` | Lower-case hex SHA-256 of the file |
| `usedBy` | Sorted list of users, for example `episode/<show>/<episode>/audio` |

Sample (size and digest are illustrative):

```json
{
  "schema": "hugo-podcasts/inventory",
  "version": 1,
  "profile": "production",
  "digestAlgorithm": "sha256",
  "assets": [
    {
      "ref": "episode/example-show/mixing/audio",
      "kind": "audio",
      "mode": "s3",
      "source": "example-show/Part 1+2.mp3",
      "destination": "shows/sample/Part 1+2.mp3",
      "publicUrl": "https://media.example.org/shows/sample/Part%201%2B2.mp3",
      "effectiveUrl": "https://media.example.org/shows/sample/Part%201%2B2.mp3",
      "mimeType": "audio/mpeg",
      "size": 4096,
      "digest": "0000000000000000000000000000000000000000000000000000000000000000",
      "usedBy": ["episode/example-show/mixing/audio"]
    }
  ]
}
```

The file has no timestamps or machine paths. The same input gives the same
bytes. The same base URL and settings are part of that input.

## Profiles

`production` (default) and `preview` (`--preview`, and `serve`) write to
separate directories under `build/podcasts/`: `production`, `preview`, and
`serve-<port>` for a running server. Preview includes drafts, scheduled and
expired content. It never changes production files.

A run removes the old catalog, inventory and feeds first and works in a temporary
directory. Only complete results are moved into place, the inventory last. So a
failed or killed run leaves no inventory, and the `public` directory of the last
successful `build` stays. Deploy only if the command succeeds. After `prepare`
alone, `public` is still from an earlier build and does not belong to the new
inventory.

Commands on the same profile wait for each other, so several can be started at
once. This does not cover a sequence such as `prepare`, `hugo`, `verify`: do not
run another `prepare` or `build` of that profile in between.

## What is selected

Only assets that selected content refers to: published shows and episodes, the
avatars of people credited in them, and shared entries they use. An asset used
several times with one reference appears once.

Never selected: unreferenced files and shared entries, assets used only by
drafts, scheduled or expired content (in production), and avatars of people
without credits.

Conflicts are errors:

- two references with the same S3 object key: declare the file once in
  `data/podcasts/assets` and use `ref`;
- two local assets with the same destination, or a local destination that
  collides with another output path;
- two references that share an address: the public or legacy URL of one is the
  public or legacy URL of the other. Spellings that RFC 3986 treats as one URL
  count as the same, such as `%62` for `b`, `%c3` for `%C3`, `:443` or a `/./`
  segment. `http` and `https` do not, and neither does a reserved character and
  its escape, such as `/` and `%2F` or `(` and `%28`. Some servers do not tell
  the latter apart, and such a pair is not reported;
- one shared asset used as two different kinds or types.

## What `verify` checks

`build` runs it; `verify` runs it on a site you rendered yourself.

- The files that `prepare` wrote are complete and belong together, according to
  [`feeds.json`](feeds.md#checks). If not, it stops here.
- The media files are still those in the inventory (`verify` only; `build` has
  just read them).
- Every show and episode page exists in the output, in every language.
- Every [feed](feeds.md#checks) is at its path, with the bytes that `prepare`
  wrote, and no feed of an earlier run is left at another path.
- What each feed [says](feeds.md#published-feeds) agrees with the catalog and
  the inventory.
- No file has a name that differs from a podcast page, feed or local asset only
  by letter case or Unicode form.
- Every local asset is in the output, with the size and digest in the inventory.
- The output has no symbolic links.
- No output file has the same bytes as the catalog, the inventory, `feeds.json`,
  an `s3` source or any other file in the media root that is not a selected local
  asset. A local asset at its own destination is allowed.

`build` hashes local assets when it publishes them and does not read them again
here. `verify` reads them all.

The search for private files compares bytes, so it does not find resized or
converted copies. `build`
also fails if Hugo reports duplicate target paths, or if Hugo has written another
file over a static file.

Never deploy `catalog.json`, `inventory.json` or `feeds.json`. Deploy only the `public`
directory.

## Publishing local files

`build` copies every selected `local` asset from its source to its destination in
the output, byte for byte and once. The inventory alone decides what is copied;
the media root is never published as a whole. `s3` assets are not copied.

- The complete source is hashed when it is published. If it is missing or differs
  from the inventory, the build fails, so a file that changes during a build is
  not published half old and half new. This also applies if nothing needs to be
  copied.
- A file that is already in the output at a destination, for example from a
  static mount, is kept if its contents are the same. Otherwise the build fails.
- Sources must be regular files or symbolic links to them within the media root.
  Anything else, such as a named pipe, is an error.
- Each build starts with an empty output, so removed assets and old destinations
  disappear.
- An unchanged file is taken over from the previous output of the profile, after
  its contents have been compared, see [hosting](hosting.md#disk-space-and-time).
  Therefore do not edit files in `public` in place.

`serve` does not copy local assets. It serves them from the media root.

If you [run Hugo yourself](../README.md#commands), note that `prepare` checks
chapters and transcripts and writes the chapter lists of the feeds. `copy-media`
and `verify` do not repeat this. They compare files with the inventory, so run
`prepare` again after you change one.

You do not need static mounts for media. In particular, do not mount the whole
media root: it would publish private and `s3` files, and `verify` fails.
