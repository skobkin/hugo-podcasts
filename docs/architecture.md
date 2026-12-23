# Architecture

## Flow

Hugo parses the content; one Go helper validates and resolves it; templates
only look up the results. So there is one parser and one place that builds
URLs.

1. **Catalog pass.** The helper runs Hugo with an extra output format on the
   home page, set through environment variables for this run only. It writes
   the parsed pages and podcast data to a temporary directory.
2. **Resolve.** The helper validates the data, applies defaults and ordering,
   claims output paths, reads media files for size and digest, and writes
   `catalog.json` and `inventory.json`.
3. **Render.** An ordinary Hugo run. Module partials read the two files.
4. **Verify.** The helper checks the rendered output.

## Packages

| Path | Contents |
|---|---|
| `cmd/podcasts` | Command line |
| `internal/build` | Hugo runs, file output, verification |
| `internal/content` | Authoring format, validation, catalog |
| `internal/inventory` | Asset resolution |
| `internal/media` | Path rules, URLs, media types, digests |
| `internal/routes` | Output path conflicts |
| `internal/fixtures` | Generator of the example media |
| `layouts` | Catalog template, lookup partials, show and episode templates |

Templates use `podcasts/show.html` and `podcasts/episode.html` (context: page)
and `podcasts/asset.html` (context: asset reference).

## Generated files

In `build/podcasts/<production|preview>/`: `catalog.json`, `inventory.json` and,
after `build`, `public/`. The helper never changes authored files.

## Offline

The helper runs Hugo with `HUGO_MODULE_PROXY=off`, so Hugo downloads no modules
during a build. Fetch dependencies during setup. The helper uses only the Go
standard library.

## Decisions

| Decision | Reason |
|---|---|
| Hugo is the only content parser | A second parser would disagree on front matter and URLs. |
| Catalog through a temporary output format | Sites need no configuration, and it is never published. |
| Templates only look up JSON | URLs and inheritance are computed once. |
| Strict decoding | A misspelled field must not be ignored silently. |
| Podcast fields under one `podcast` map | No collision with `type`, `url` or `layout`. |
| IDs and GUIDs are authored | Renaming must not change identity. |
| Digests of front matter, settings and data in the catalog | Rendering with outdated data fails (`serve` warns). |
| Own claim check of output paths | Hugo's duplicate warning does not cover static files. |
| `+` encoded as `%2B` | S3-compatible services may read `+` as a space. |
| Combining characters rejected | Enforces NFC for common scripts without a dependency. |

## Limitations

- Feeds, a player, media copying and uploads are outside the current code.
- Languages cannot have different base URLs or podcast settings.
- `uglyURLs` cannot be combined with `defaultContentLanguageInSubdir`: Hugo
  0.173.0 itself then writes the default home page twice.
- Pages with `build.list: never` are not listed by Hugo, so they cannot be
  podcast pages.
- The home page must keep its configured outputs: `outputs` in its front matter
  or in a language's configuration, or disabling the home page, hides the
  catalog, and `prepare` fails.
- Hugo does not tell the output path of a bundled file that front matter gives
  another `name`. The bundled files of such a page are not checked for
  conflicts. Neither is a static file at the path of a file bundled with a home
  page, because the catalog pass writes both to the same place.
- If each language has its own content directory, Hugo publishes a file bundled
  with a translated page below that language. The conflict check expects it at the
  page of the first language instead. It can therefore report a conflict that does
  not exist, or miss a static file that the bundled file overwrites.
- Conflicts with files that Hugo generates without a page, such as `404.html`,
  are found after rendering and reported without the owners.
- Hugo's `versions` and `roles` dimensions are untested.
- Letter case is compared with Unicode simple folding, without locale rules.
  A case-only difference is rejected only if a podcast page, feed or asset is
  involved.
- Paths are not Unicode-normalized; some decomposed forms are rejected instead.
- Each `prepare` copies the static files once to learn their output paths. Keep
  large media in the media root, not in `static`.
- `serve` prepares data once and does not run `verify`.

## Add a field

1. Add it to `showFields` or `episodeFields` in `internal/content/source.go`.
   Decoding is strict, so an undeclared field is an error.
2. Add it to `Show` or `Episode` in `internal/content/catalog.go`.
3. Copy, default and validate it in `internal/content/resolve.go`. For a media
   file, use the `asset` method so that it enters the inventory.
4. Use it in a template.
5. Document it in [authoring](authoring.md) and add tests.

Increase `CatalogVersion` if the change breaks readers of the catalog.
