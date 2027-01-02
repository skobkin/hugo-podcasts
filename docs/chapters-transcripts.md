# Chapters and transcripts

An episode can have one chapters file and any number of transcripts. The episode
page and the [feed](feeds.md) refer to the same files, so you maintain each of
them once.

## Minimal example

```yaml
---
title: Pilot
type: podcast-episode
date: 2024-03-01T09:00:00+01:00
podcast:
  id: pilot
  guid: my-show-0001
  audio: pilot.mp3
  duration: 300
  chapters: chapters/pilot.json
  inlineChapters: auto
  transcripts:
    - source: texts/pilot.en.srt
---
Our first episode.
```

`media/chapters/pilot.json`:

```json
{
  "version": "1.2.0",
  "chapters": [
    { "startTime": 0, "title": "Intro" },
    { "startTime": 211.3, "title": "Next" }
  ]
}
```

`media/texts/pilot.en.srt`:

```
1
00:00:01,000 --> 00:00:04,000
Welcome to the show.
```

The item of the feed then has these tags, here for a show with
`spokenLanguages: [en]`:

```xml
<podcast:chapters url="https://podcast.example.org/chapters/pilot.json" type="application/json+chapters"></podcast:chapters>
<podcast:transcript url="https://podcast.example.org/texts/pilot.en.srt" type="application/x-subrip" language="en"></podcast:transcript>
```

## Fields

| Field of an episode | Meaning |
|---|---|
| `chapters` | An [asset](assets.md#forms) in the [JSON Chapters format](https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/examples/chapters/jsonChapters.md), version 1. |
| `inlineChapters` | `off`, `manual` or `auto`: the [list in the text](#inline-chapters) of the item. By default that of the show, which is `off`. |
| `transcripts` | A list. Each entry is a map with the asset fields and those below. |

| Field of a transcript | Meaning |
|---|---|
| `language` | Language tag. See [languages](#languages). |
| `format` | `srt`, `vtt`, `json` or `html`. By default the file extension. |
| `rel` | `captions`, or omitted. See [captions](#captions). |

All of them are optional. A file that you declare must exist. Shared entries of
`data/podcasts/assets` work with `ref`.

## One file for every consumer

| Consumer | What it gets |
|---|---|
| Episode page | A direct link to each file, without JavaScript. Its type, size and digest are in the technical details. |
| Feed | `podcast:chapters` once, and one `podcast:transcript` for each transcript, in the written order. Never in the channel. |
| Apps without chapter support | The [inline list](#inline-chapters), made from the chapters file. |
| Themes and players | The [same addresses](#themes-and-players). |

The files are published byte for byte. Nothing is converted, corrected or
generated from them, and their contents are not copied into pages, the catalog
or the feed, except for the inline list of chapter titles.

The build never requests an address that a file contains, such as `img` or `url`
of a chapter, and does not copy or check what is there. An app may load those
addresses, for example the pictures in `img`. So use only addresses that you
want listeners to contact.

## Inline chapters

The mode changes only the text of the feed item. The two tags above do not
depend on it, and neither does the page.

| Mode | The text of the item |
|---|---|
| `off` | As you wrote it. |
| `manual` | As you wrote it. Use it to say that your own timestamps are the list. |
| `auto` | Your text, followed by the visible chapters. |

With `auto`, the end of `description` and of `content:encoded` is:

```html
<p>00:00:00 Intro<br>
00:03:31 Next<br>
00:05:02 #3</p>
```

- Seconds are rounded down: 211.3 is `00:03:31`. The file keeps the exact value.
  Two chapters within one second give two lines.
- A chapter with `"toc": false` is left out. It stays in the file.
- A chapter without a title, or with a blank one, is shown as `#N`. N is its
  position among the listed chapters, from 1.
- A title is written on one line, and `<`, `>`, `&` and quotes are escaped.
- Without a chapters file, or without a listed chapter, nothing is added.
- The list follows the text, or the plain `description` of an episode without
  content. An item with neither has the list alone.

**The build never looks for timestamps in your text.** An episode whose text
already has hand-written ones, in a show with `auto`, would get a second list.
Set `inlineChapters: manual` on such an episode.

## Checks

`prepare`, `build` and `serve` read every chapters file and every transcript
except HTML, and compare them with the [inventory](assets.md#inventory) first. A
shared file is checked for each episode that uses it. An error stops the build,
and the previous output stays. A message names the episode, the field, the file
and the chapter or cue, such as:

```
episode "dawn" of show "field-notes": podcast.transcripts[0]: file "texts/dawn.srt": cue 1 (line 1): ...
```

It never repeats a title, a text or an address from the file. For one file, at
most 10 problems are listed, and then how many more there are. Warnings are
limited in the same way.

Every checked file must be UTF-8 and at most 64 MiB. No time may be negative or
above 1,000,000,000 seconds. In JSON files, a byte order mark and data after the
root object are errors, field names must match exactly, including letter case,
`null` means absent, and unknown fields are allowed. A key must not appear
twice in one object, at any depth.

| Format | What must hold |
|---|---|
| Chapters JSON | A root object with `version` (a string: `1`, `1.x` or `1.x.y`) and an array `chapters`, which may be empty. Each chapter has `startTime`, not lower than that of the chapter before it. Equal is fine. |
| SRT | Each cue is a number line, a timing line `00:00:01,000 --> 00:00:04,000` and then its text. Blank lines separate cues. Minutes and seconds are below 60. Numbers need not be consecutive. A byte order mark is allowed, and lines may end in LF, CRLF or CR. Position coordinates (`X1:`...) may follow the times. |
| WebVTT | The first line is `WEBVTT`, alone or followed by a space or tab and text. An empty line ends the header and each cue. `NOTE` blocks are skipped. So are `STYLE` and `REGION` blocks before the first cue; after it, those words are only identifiers of cues. A cue may have an identifier and settings. A timing line has a space or tab on both sides of `-->`, which appears in timing lines only. A byte order mark is allowed. Cues are in the order of their starts. |
| Transcript JSON | A root object with `version`, as above, and an array `segments`. Each segment has `startTime`, a string `body` and, if you like, `endTime` and a string `speaker`. |
| HTML | Nothing. |

Optional fields of chapters:

| Field | Rule |
|---|---|
| `endTime` | A number greater than `startTime`. Gaps and overlaps between chapters are fine. |
| `title` | A string that XML can represent. |
| `toc` | `true` or `false`. |
| `img`, `url` | A string: empty, or an absolute URL without a user name, password or signature parameter. Characters need not be percent-encoded, except that a `%` must start a valid escape. No spaces around it. Schemes such as `mailto` are fine, but not `javascript`, `vbscript`, `data` or `file`. |
| `location` | An object with non-empty strings `name` and `geo`. |

At the root, `author`, `title`, `podcastName`, `description` and `fileName` are
strings and `waypoints` is `true` or `false`, if present.

A transcript needs at least one cue. A cue must not end before it starts.
Overlapping cues are fine.

The checks are about structure and times. They do not compare the text with the
audio, and do not check WebVTT cue settings, markup inside cues, the value of
`geo` or whether any address answers. No check renders subtitles, so look at
them in a player too.

### Duration

With a [`duration`](authoring.md#episode-podcast-in-an-episode-page), no start
and no end of a chapter, cue or segment may be more than 1 second after it.
Exactly one second is fine. The duration is in whole seconds and may have been
rounded either way, while the files have fractions. Without a `duration`, this
check is skipped. A gap at the end of an episode is fine.

### Warnings

A warning does not stop the build. The file is published unchanged.

| Warning | Note |
|---|---|
| Cues that last no time (end equals start) | One warning names up to five of them. If no cue of the file lasts any time, it is an error. A JSON segment without `endTime` counts as lasting. |
| SRT or JSON cues that start before the one above them | One warning, also up to five. In WebVTT this is an error, because its standard forbids it. |

## Captions

```yaml
transcripts:
  - source: texts/pilot.en.srt
    rel: captions
```

`rel="captions"` in the feed tells an app that the file can be shown as closed
captions, in time with the audio. Set it for a file whose times match the audio,
for example an SRT that you have migrated. Leave it out for a text that is only
for reading. The build cannot tell the two apart and never sets it.

`captions` is the only value. It needs `srt`, `vtt` or `json`. With `html` it is
an error, because HTML has no times that the build can check.

## Languages

Without `language`, a transcript has the first of the
[`spokenLanguages`](authoring.md#episode-podcast-in-an-episode-page) of the
episode. The feed always states the language.

Each pair of language and format may appear once. `en-GB` and `en-gb` are the
same language here. The feed keeps the spelling that you wrote.

## HTTPS

The podcast namespace requires `https`. If the address of a chapters file or a
transcript does not use it, the feed leaves out that tag, and the build warns
with the episode and the field. The file is still published, the page still
links it, and the inline list is still written.

- On a site with an `http` base URL, this concerns every `local` file. A
  [`legacyURL`](assets.md#legacy-urls) with `http` has the same effect.
- `serve` is the exception: the feeds of the preview refer to `local` files on
  the preview server. A `--preview` build is not an exception.

Apps and browser players that read these files from another origin also need
[CORS headers](hosting.md#cross-origin-access) and the right
[media types](hosting.md#media-types).

## Move from an old podcast

| What you have | What to do |
|---|---|
| Show notes with hand-written timestamps | Keep them, and set `inlineChapters: manual` if the show has `auto`. |
| Show notes without a list, and chapter data | Write a chapters file and use `auto`. |
| SRT files | Use them as they are. Add `rel: captions` if their times match the audio. |
| Old audio addresses | Keep them with [`legacyURL`](assets.md#legacy-urls). |
| Old addresses of transcripts or chapters | Only if something else still needs them: `legacyURL` works for these too. It must be `https` for the feed, and you have to keep the file there. |

A show that uses `auto` for new episodes, in `content/talks/_index.md`:

```yaml
---
title: Long Talks
type: podcast-show
podcast:
  id: talks
  inlineChapters: auto
  spokenLanguages: [en]
---
```

An old episode with its own list, in `content/talks/episodes/imported.md`:

```yaml
---
title: An old talk
type: podcast-episode
date: 2019-07-10T18:00:00+00:00
podcast:
  id: imported
  guid: {value: "https://old.example.net/?p=12", isPermaLink: false}
  duration: 3600
  audio:
    source: talks/imported.mp3
    legacyURL: https://old.example.net/audio/talk-1.mp3
  chapters: talks/imported.chapters.json
  inlineChapters: manual     # the text below has its own list
  transcripts:
    - source: talks/imported.srt
      rel: captions
---
- 00:00 Welcome
- 12:30 Questions
```

The files are `media/talks/imported.chapters.json`:

```json
{
  "version": "1.2.0",
  "chapters": [
    { "startTime": 0, "title": "Welcome" },
    { "startTime": 750, "title": "Questions" }
  ]
}
```

and `media/talks/imported.srt`, as it came from the old platform.

The item keeps its GUID, enclosure address and text. It gains the chapters and
the transcript tag. For the other tags of a moved show, see
[move an existing podcast](podcasting2.md#move-an-existing-podcast).

## Themes and players

`podcasts/episode.html` takes a page and returns its episode. `chapters` and the
`asset` of each transcript are references. `podcasts/asset.html` turns a
reference into the [inventory entry](assets.md#inventory), or `false` for an
empty one. It is the only source of media addresses in templates, and it uses
the right address under `hugo server`.

```go-html-template
{{ with partial "podcasts/episode.html" . }}
  {{ with partial "podcasts/asset.html" .chapters }}
    <div data-chapters-url="{{ .effectiveUrl }}"></div>
  {{ end }}
  {{ range .transcripts }}
    {{ $t := . }}
    {{ with partial "podcasts/asset.html" $t.asset }}
      <a href="{{ .effectiveUrl }}" type="{{ .mimeType }}" hreflang="{{ $t.language }}"
         data-format="{{ $t.format }}"{{ with $t.rel }} data-rel="{{ . }}"{{ end }}>Transcript</a>
    {{ end }}
  {{ end }}
{{ end }}
```

A script can also read what the module's episode page already has, besides the
[other stable attributes](pages.md#markup-for-scripts):

| Element | Attributes |
|---|---|
| `section[data-podcast-chapters]` | Holds the link to the chapters file. |
| `section[data-podcast-transcripts]` | Holds the list of transcripts. |
| `section[data-podcast-audio] audio` | The recording. Use this element, not a second one, as in [scripts that use the player](player.md#scripts-that-use-the-player). |
| `li[data-podcast-transcript]` | The language, and `data-podcast-format` and, for captions, `data-podcast-rel`. |
| `a[data-podcast-asset]` | The reference. `href` is the address, `type` the media type and, for a transcript, `hreflang` the language. |

## Not part of the module yet

There are no interactive chapters and no search in transcripts. The page does not
show the text of a transcript or the titles of chapters. Your own script can use
[links to a time](player.md#chapters-and-transcripts).
