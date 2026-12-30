# Authoring

## Minimal show and episode

`content/my-show/_index.md`:

```yaml
---
title: My Show
type: podcast-show
podcast:
  id: my-show
---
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
```

`media/pilot.mp3` must exist.

The default media mode is `local`: `build` copies the file into the site. See
[hosting](hosting.md) for this and for S3.

## File locations

| What | Where |
|---|---|
| Site settings | `params.podcasts` in the site configuration |
| Show | An `_index.md` with `type: podcast-show` |
| Episode | A regular page with `type: podcast-episode`, anywhere below the show section. An `episodes/` subdirectory is a convention. |
| [Pages of a show](#pages-of-a-show) | Any regular page or section below the show section with `type: podcast-archive`, `podcast-links` or `podcast-follow` |
| [Credits index](#list-all-contributors) | Any regular page or section with `type: podcast-credits` |
| People | `data/podcasts/people.yaml` |
| Licenses | `data/podcasts/licenses.yaml` |
| Shared assets | `data/podcasts/assets.yaml` |
| Media files | `media/` in the site directory |

Each data file is a map from ID to object. An episode belongs to the nearest
show above it. If you set the type of episodes with `cascade`, limit it to
`kind: page`, because a section cannot be an episode.

Hugo's own fields are used as usual: `title`, `date`, `publishDate`,
`expiryDate`, `draft`, `aliases`, `url`, `translationKey`. Everything specific
to podcasts is under `podcast`. Pages of other types must not have it.

Unknown fields in `podcast`, `params.podcasts` and data entries are errors.
Front matter and configuration keys are case-insensitive, because Hugo
lower-cases them.

An **ID** contains only lower-case ASCII letters and digits, with single `.`,
`_` or `-` between them.

URL fields must be absolute `http` or `https` URLs, already percent-encoded,
without a user name, password or signature query parameter.

## Site settings (`params.podcasts`)

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `license` | license choice | no | none | License for shows and episodes without their own. |
| `media.root` | path | no | `media` | Media directory inside the site. It cannot be inside a Hugo directory such as `static`, `assets` or `content`. |
| `media.mode` | `local` or `s3` | no | `local` | Default publishing mode. |
| `media.s3.publicBaseURL` | URL | if any asset is `s3` | none | Public HTTPS base URL. |
| `media.s3.prefix` | path | no | empty | Prefix of object keys. |

Do not set `profile` or `dataDir` in the configuration; the helper does. Only a
preview that you render yourself needs the [profile](hosting.md#separate-jobs).
The settings must be the same for all
languages, so do not put them below `languages`.

```toml
[params.podcasts.license]
id = "cc-by-4-0"

[params.podcasts.media]
mode = "local"

[params.podcasts.media.s3]
publicBaseURL = "https://media.example.org/"
prefix = "shows/"
```

## Show (`podcast` in the show's `_index.md`)

| Field | Type | Required | Default or inheritance | Meaning |
|---|---|---|---|---|
| `id` | ID | yes | | Stable identity, unique in the site. |
| `guid` | UUID of version 5 | no | none | Public [show identifier](podcasting2.md#show-guid), unique in the site. |
| `feedLanguage` | language tag | no | locale of the page's language | Language of the feed. |
| `spokenLanguages` | list of tags | no | `[feedLanguage]` | Languages spoken in episodes. |
| `author` | string | no | none | Author. |
| `owner` | `name`, `email` | no | none | Feed contact. `name` is required if `owner` is set. The `email` is public in the feed. |
| `copyright` | string | no | none | Copyright notice. |
| `explicit` | true or false | no | not stated | [Explicit content](#explicit-content). The module does not require it, but [Apple does](feeds.md#apple-podcasts). |
| `showType` | `episodic`, `serial` | no | `episodic` | Show type. In a serial show, Apple requires `episode` for every episode. |
| `categories` | list of [category](#category) | no | none | Feed categories. |
| `artwork` | [asset](assets.md) image | no | none | Cover. |
| `banner` | asset image | no | none | Banner. |
| `credits` | list of credit | no | none | Show credits. Episodes do not inherit them. |
| `license` | license choice | no | site | License. |
| `platforms` | list of link | no | none | Listening platforms. |
| `social` | list of link | no | none | Social profiles. |
| `fediverse` | [`handle` and `profile`](#fediverse) | no | none | Account of the show in the Fediverse, for pages. |
| `feedPath` | path | no | `feed.xml` | Where the [feed](feeds.md) is published: relative to the show page, or to the site root with a leading `/`. |
| `hubs` | list of URL | no | none | WebSub [hubs](feeds.md#hubs) that the feed announces. |
| `inlineChapters` | `off`, `manual`, `auto` | no | `off` | [Chapter list](chapters-transcripts.md#inline-chapters) in feed items. Write `"off"` in quotes. |

These are for the [Podcasting 2.0 tags](podcasting2.md) of the feed only. None is
required, and without them the feed does not have the tag.

| Field | Type | Meaning |
|---|---|---|
| `medium` | `podcast`, `music`, `audiobook`, `newsletter`, `blog`, `course` | [Kind of content](podcasting2.md#medium). |
| `locked` | `"yes"`, `"no"`, or `value` and `owner` | Whether other platforms may [import the feed](podcasting2.md#lock). The email in `owner` is public. |
| `updateFrequency` | string | [Schedule](podcasting2.md#update-frequency) in plain words. |
| `txt` | list of `value` and optional `purpose` | [Text records](podcasting2.md#funding-and-text-records), such as verification codes. |
| `funding` | list of `url` and `text` | [Funding links](podcasting2.md#funding-and-text-records). |
| `seasons` | list of `number` and `name` | [Names of seasons](podcasting2.md#numbers). |
| `trailers` | list of `episode`, or `id`, `title`, `date`, `audio`; and `season` | [Trailers](podcasting2.md#trailers) of the show or a season. |

## Episode (`podcast` in an episode page)

| Field | Type | Required | Default or inheritance | Meaning |
|---|---|---|---|---|
| `id` | ID | yes | | Stable identity, unique in the show. |
| `guid` | string, or `value` and `isPermaLink` | yes (a preview only warns) | | Public item identifier, unique in the show. |
| `episodeType` | `full`, `bonus`, `trailer` | no | `full` | Episode type. |
| `season` | whole number, 0 or above | no | none | Season number. |
| `episode` | whole number, 0 or above | no | none | Episode number. |
| `episodeDisplay` | string | no | none | Text that apps may show [instead of the number](podcasting2.md#numbers). |
| `duration` | whole seconds above 0 | no | none | Duration. It is not read from the audio. |
| `explicit` | true or false | no | show | Explicit content. |
| `spokenLanguages` | list of tags | no | show | Spoken languages. |
| `audio` | asset audio | yes | | The audio file. |
| `artwork` | asset image | no | show | Cover. |
| `banner` | asset image | no | none | Banner. |
| `chapters` | asset chapters | no | none | [Chapters](chapters-transcripts.md) in the JSON Chapters format. |
| `inlineChapters` | `off`, `manual`, `auto` | no | show | [Chapter list](chapters-transcripts.md#inline-chapters) in the text of the feed item. |
| `transcripts` | list of transcript | no | none | [Transcripts](chapters-transcripts.md). See below. |
| `credits` | list of credit | no | none | Episode credits. |
| `license` | license choice | no | show, then site | License. |
| `platforms` | list of link | no | none | Episode on listening platforms. |
| `discussion` | [discussion](#discussion) | no | none | `rootURI` identifies the thread; `url` opens it in a browser. |
| `txt` | list of `value` and optional `purpose` | no | none | [Text records](podcasting2.md#funding-and-text-records) of the feed. |
| `funding` | list of `url` and `text` | no | none | [Funding links](podcasting2.md#funding-and-text-records) in the feed. |

The Hugo field `date` (or `publishDate`) is required. It is the publication
time. Every show and episode page, translations included, needs a `title`.

A transcript is a map. It takes the [asset fields](assets.md#forms) (`source`,
`destination`, `mode`, `legacyURL`, or `ref`) and:

| Field | Required | Default | Meaning |
|---|---|---|---|
| `language` | no | first spoken language | Language of the text. |
| `format` | no | file extension | `srt`, `vtt`, `json` or `html`. |
| `rel` | no | none | `captions` for a [timed transcript](chapters-transcripts.md#captions). |

Each pair of language and format may appear once, whatever the
[letter case](chapters-transcripts.md#languages) of the language.

## Person (`data/podcasts/people`)

| Field | Type | Required | Meaning |
|---|---|---|---|
| (key) | ID | yes | Used in credits. |
| `name` | string | yes | Name. |
| `names` | map of language key to name | no | Translated names. A blank one counts as absent. Letter case does not matter in a key, so `pt-BR` and `pt-br` together are an error. |
| `url` | URL | no | Profile page. |
| `avatar` | asset image | no | Picture. |
| `social` | list of link | no | Social profiles. |

## Credit

| Field | Type | Required | Meaning |
|---|---|---|---|
| `person` | person ID | yes | Who. |
| `group` | string | no | For example `cast` or `crew`. In a feed, a missing group [means `cast`](podcasting2.md#people). |
| `roles` | list of strings | yes, at least one | For example `host`. |

## Link (`platforms`, `social`)

| Field | Required | Meaning |
|---|---|---|
| `name` | yes | Display name. |
| `url` | yes | URL. |
| `platform` | no | Identifier for templates, for example to pick an icon. |

## Discussion

| Field | Required | Meaning |
|---|---|---|
| `rootURI` | no | Absolute URI of the first post, with any scheme. |
| `url` | no | Address to open in a browser. |
| `protocol` | no | `activitypub` if `rootURI` is a post there. Only then the feed [names the discussion](podcasting2.md#discussion). |

## License (`data/podcasts/licenses`)

| Field | Required | Meaning |
|---|---|---|
| (key) | yes | ID used in license choices. |
| `name` | yes | License name. |
| `url` | no | License text. |
| `identifier` | no | Public name in [feeds](podcasting2.md#licenses), such as `cc-by-4.0`. No whitespace around it. Without it, the license is on pages only. |

A **license choice** (in site settings, show or episode):

| Field | Required | Meaning |
|---|---|---|
| `id` | yes, unless `optOut` | License ID. |
| `attribution` | no | Attribution text. |
| `exceptions` | no | Parts not covered. |
| `terms` | no | `identifier` and `url` of a public text that states the [exceptions](podcasting2.md#exceptions), for feeds. |
| `optOut` | no | `true` means no license. No other field may be set. |

The nearest choice wins: episode, then show, then site. It replaces the
inherited one completely, including attribution and exceptions. These two texts
are not translated. On pages in another language they are marked with the
language of the page that states them, or with the default language for the site
settings.

A show or episode page shows its license in effect. Without one it has no
license section.

## Category

| Field | Required | Meaning |
|---|---|---|
| `name` | yes | Category. |
| `subcategories` | no | List of names. |

```yaml
categories:
  - name: Technology
  - name: Society & Culture
    subcategories: [Documentary, Personal Journals]
```

Names are written to the feed as they are and in this order. Put the most
relevant category first, because a directory may use only some of them. The
module does not compare the names with a list; see
[directory requirements](feeds.md#rss-and-directories).

## Fediverse

The account of a show on a server such as Mastodon. It is for pages only; the
feed does not change.

```yaml
fediverse:
  handle: "@example_show@social.example.net"
  profile: "https://www.example.net/@example_show"
```

| Field | Required | Meaning |
|---|---|---|
| `handle` | yes | The complete handle, `@user@host`. |
| `profile` | yes | URL of the profile. |

`user` has ASCII letters, digits, `_`, `.` and `-`, and begins and ends with a
letter, digit or `_`. `host` is a host name with at least one dot, and may have a
port. The module neither completes a handle nor derives one value from the
other. Their hosts may differ.

# How to

## Identity

| Name | Purpose | Unique in |
|---|---|---|
| show `id` | Internal reference to a show | the site |
| show `guid` | Public show identifier | the site |
| episode `id` | Internal reference to an episode | its show |
| episode `guid` | How podcast apps recognize an item | its show |
| trailer `id` | Internal reference to a [trailer](podcasting2.md#trailers) with audio of its own | the trailers of its show |
| page URL | Web address; may change | the whole output |

IDs and GUIDs are never derived from file names, titles or URLs. Quote GUIDs:
YAML reads `0012` as a number and the value is lost.

## Freeze a GUID before first publication

A production build fails for an episode without a GUID and prints the line to
add:

```
content file my-show/episodes/pilot.md (en): podcast.guid: is required and must never change after publication; to use the current address, add: guid: "https://site.example.org/radio/my-show/episodes/pilot/"
```

Copy it into the page and commit it. The build never writes it for you. Take
the value from a run with your production base URL. A preview only warns and
suggests no value. Never change a GUID after publication.

A GUID is kept exactly as written. The map form also records `isPermaLink`,
which may be `true` only for an `http` or `https` address with a host name. RSS readers treat an
omitted flag as true, so the feed adds `false` to other values; see
[GUID](feeds.md#guid).

```yaml
guid:
  value: "example-show-0002"
  isPermaLink: false
```

## Rename a page

Move or rename the file and add the old address to `aliases`. Do not change
`id`, `guid`, `date` or `audio`.

```yaml
# was episodes/pilot.md, now episodes/getting-started.md
aliases: ["/my-show/episodes/pilot/"]
date: 2024-03-01T09:00:00+01:00
podcast:
  id: pilot
  guid: "https://site.example.org/radio/my-show/episodes/pilot/"
  audio: pilot.mp3
```

A leading `/` means the site root, below the base URL path (`/radio/` here), so
do not repeat that path.

## Keep a historical URL-shaped GUID as an alias

An imported GUID may be a URL that never matched the current page. Keep it in
`guid`. If it points to your site and should still work there, add its path as
one more alias:

```yaml
aliases: ["/my-show/episodes/pilot/", "/2019/07/first-episode.html"]
podcast:
  id: pilot
  guid:
    value: "https://site.example.org/radio/2019/07/first-episode.html"
    isPermaLink: true
```

An alias covers a path only. It cannot serve addresses with a query, such as
`?p=12`.

## Explicit content

`explicit` has three states. The catalog keeps the written value and the
effective one.

| Show | Episode | Effective for the episode |
|---|---|---|
| omitted | omitted | not stated |
| true | omitted | true |
| false | omitted | false |
| any | true | true |
| any | false | false |

## Ordering

Episodes are ordered by publication instant, newest first. Episodes published
at the same instant are ordered by `id`. Time zone offsets are taken into
account; season and episode numbers are not.

A time without an offset is read in the site's `timeZone`. Write the offset.

Drafts, scheduled and expired episodes are left out of production builds and
included with `--preview`.

## Translations

One logical show or episode has one page per language, all with the same
`podcast.id`. Hugo must link them as translations (same path, or the same
`translationKey`).

Only one of these pages carries podcast metadata. The others repeat `type` and
`podcast.id` only:

```yaml
---
title: Первые шаги
type: podcast-episode
podcast:
  id: pilot
---
```

The page with metadata also supplies the publication time, and its language is
the primary language. It must be part of the build: a translation of a draft
page fails. An episode may be translated even if the show is not: it then
belongs to the nearest show section in another language. If several shows are
possible, the show of the episode's translation is taken. If that does not
decide either, the build fails; translate the `_index.md` of the show.

Different shows may use the same path in different languages. Give their pages
different `translationKey` values.

If no page of
a show has metadata besides `id`, the page in the default language is primary. A
show without a page in the default language needs one more field, for example
`feedLanguage`.

Translations do not create more episodes or media files. These languages are
separate:

| Language | Set by |
|---|---|
| Interface | The Hugo site language and the strings in `i18n`; see below |
| Page | The language of the content file |
| Feed | `feedLanguage` |
| Spoken | `spokenLanguages` |
| Transcript | `transcripts[].language` |

The module has interface strings in English and Russian. Hugo falls back to the
strings of the default content language only. If that is another language, copy
the module's `i18n/en.toml` to `i18n/<language>.toml` in your site and translate
it. The build fails if there are no strings. Strings in your site override those
of the module. After an update of the module, compare your copy with
its `i18n/en.toml`. If your site has a [credits index](#list-all-contributors),
the build reports missing strings of it, but not all others.

## People and multiple roles

```yaml
credits:
  - person: ada
    group: cast
    roles: [host]
  - person: ada
    group: crew
    roles: [composer, editor]
```

Every distinct combination of person, group and role is kept, in the written
order. Exact repetitions are dropped. A missing person is an error. So is a role
that is empty or only whitespace, or a group that is only whitespace.

A show or episode page lists its own contributors once each, in the order of
their first credit. Show credits are not repeated on episodes, neither there nor
in the feed, where the credits of an episode [replace those of the
show](podcasting2.md#people). Only `name` is
required: without `url` the name is plain text, and a picture and social
profiles are optional.

Roles and groups are free text. The module translates the roles `host`, `editor`,
`producer`, `composer` and `guest` and the groups `cast` and `crew`; others are
shown as written. To translate one, add a string to your site's `i18n` files, for
example `podcasts_role_narrator`.

## List all contributors

To get a page with everyone who is credited, add a page of the type
`podcast-credits`. This is all it needs, for example in `content/credits.md`:

```yaml
---
title: Contributors
type: podcast-credits
---
Text before the list. It may be empty.
```

The site chooses the path, title and text; `url:` and `aliases` work as usual. A
section (`credits/_index.md`) works too. The page takes no `podcast` fields. The
module does not touch a page at `/credits/` without this type.

For the index in more languages, add a page for each. A language can have one
index. Its pages may have different paths; use the same `translationKey` then if
Hugo should link them as translations.

If there is an index:

- every show and episode page links to it;
- every credit links to the person's entry, whose fragment is
  `#podcast-person-<person ID>`;
- pages in a language without an index link to the one in the default language,
  or else in the first language that has one.

Without an index, there are no such links.

**Who is listed.** People with a credit in a show or episode that is part of the
build, so drafts, scheduled and expired content count only with `--preview`.
Records without a credit are left out. The person ID decides who is the same
person: two IDs with the same name are two entries.

**Order.** People are ordered by the name shown, by the sorting rules of the
page's language, and then by ID. So the order can differ between languages. The
shows of a person are ordered by show ID. In each, the credits for the show itself
come first, then episodes, newest first. Roles keep the written order.

**What is linked.** Each credited show and episode is listed once, with all roles
of the person. The heading above them only names the show. It does not mean that
the person is credited for the show itself: only an entry marked “show” does.

**Languages.** Names use `names`, or else `name`. Titles and links use the
language of the page, or else the primary page of the show or episode.

**Example.** `make serve` in a checkout of the module shows the example site. The
index is at `http://localhost:1313/radio/credits/` and
`http://localhost:1313/radio/ru/credits/`. Ada is credited there for a show, for
an episode of it, and for an episode of `field-notes` whose show does not credit
Ada. `field-notes` is not translated, so the Russian index links to its English
pages.

Links to a person use the ID, so changing an ID breaks them. Do not use HTML IDs
that begin with `podcast-person-` in the text of the page. In themes, override
`podcasts/credits-page.html` for the page or `podcasts/credits.html` for the list
on shows and episodes.

## Pages of a show

Besides its own page and its episodes, a show can have pages of three types:

| Type | Page |
|---|---|
| `podcast-archive` | All episodes |
| `podcast-links` | Where to listen and follow |
| `podcast-follow` | How to follow the show in the Fediverse; needs [`fediverse`](#fediverse) |

```yaml
---
title: All episodes
type: podcast-archive
---
```

The site chooses the path, title and text. A regular page or a section works, and
it takes no `podcast` fields. None of them is required.

**Ownership.** A page belongs to the nearest show above it, exactly as an episode
does, also in a translation. The address plays no part. A section of one of these
types does not own the episodes below it: they still belong to the show.

**Languages.** Add a page for each language. A show can have one page of each
type per language.

For examples and what the pages show, see [pages](pages.md#optional-pages).

## Routes

Hugo decides page addresses; the module checks them.

- A leading `@` is part of the path: `content/@example-show/` is served at
  `/@example-show/`.
- Hugo lower-cases paths made from file names (`My-Show` becomes `/my-show/`)
  unless you set `disablePathToLower`.
- `url:` sets an address and keeps its letter case. Write it with a leading `/`;
  it is placed below the base URL path.
- A `url:` or alias without a file extension is a directory: `/a/b` and `/a/b/`
  both write `a/b/index.html`. `/a/b.html` writes that file. With `uglyURLs`, an
  alias `/a/b` writes `a/b.html`.
- An alias keeps its letter case. A relative alias is resolved next to the page.

## Route conflicts

A build fails and names the path when:

- two owners write the same file (`/x/` and `/x/index.html` are the same);
- two paths differ only by letter case or Unicode form, and at least one belongs
  to a podcast page, feed or media file;
- a path is a file for one owner and a directory for another.

Owners are pages in every language and output format, aliases, files bundled
with pages, static files, feeds of shows and local media destinations. The
message names both owners. Conflicts of bundled files and processed resources are
only visible in the rendered site, so `build` finds them, but `prepare` and
`serve` do not, and the message names only the other owner. The same applies to a
static file that Hugo also generates, such as `static/404.html` in a site with a
404 template, or `static/robots.txt` with `enableRobotsTXT`.

```
output path "/my-show/index.html" is claimed by both an alias of content file old.md (en) and content file my-show/_index.md (en)
```

Do not put audio or video files in the bundle of a show or episode page, or of an
archive, links or follow page. Hugo would publish them as they are, so this is an
error. With `episodes/_index.md`, files in `episodes/` and its subdirectories
belong to the bundle of that page, unless a page bundle of their own holds them.
