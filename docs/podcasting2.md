# Podcasting 2.0 tags

The [feeds](feeds.md) can contain tags of the
[Podcast Namespace](https://podcasting2.org/docs/podcast-namespace),
`https://podcastindex.org/namespace/1.0`. This page says what each one is made
of. The fields themselves are listed in [authoring](authoring.md).

- Every field here is optional. People, numbers and the show GUID come from fields
  that you may already have. All other tags appear only if you ask for them.
- Everything in a feed is public, also email addresses and verification codes.
- The build never guesses a value from another field and never makes a network
  request to check one.

## Minimal example

`content/my-show/_index.md`:

```yaml
---
title: My Show
type: podcast-show
podcast:
  id: my-show
  medium: podcast
  updateFrequency: Sporadically
  credits:
    - person: ada
      group: Cast
      roles: [Host]
---
```

```xml
<podcast:medium>podcast</podcast:medium>
<podcast:updateFrequency>Sporadically</podcast:updateFrequency>
<podcast:person role="Host" group="Cast">Ada Example</podcast:person>
```

## Tags

In the channel:

| Tag | Source |
|---|---|
| `podcast:guid` | [`guid`](#show-guid) of the show |
| `podcast:medium` | [`medium`](#medium) |
| `podcast:locked` | [`locked`](#lock) |
| `podcast:updateFrequency` | [`updateFrequency`](#update-frequency) |
| `podcast:trailer` | [`trailers`](#trailers), in the written order |

In an item:

| Tag | Source |
|---|---|
| `podcast:season` | `season`, with the name from the [`seasons`](#numbers) of the show |
| `podcast:episode` | `episode`, with `episodeDisplay` |
| `podcast:socialInteract` | [`discussion`](#discussion) with a `protocol` |
| `podcast:chapters` | [`chapters`](chapters-transcripts.md) |
| `podcast:transcript` | each of the [`transcripts`](chapters-transcripts.md), in the written order |

In both, each from the fields of the show or the episode itself:

| Tag | Source |
|---|---|
| `podcast:person` | [`credits`](#people) |
| `podcast:license` | [`license`](#licenses) in effect |
| `podcast:funding` | [`funding`](#funding-and-text-records) |
| `podcast:txt` | [`txt`](#funding-and-text-records) |

A tag or an attribute without a source is left out.

### Requirements and recommendations

The build enforces what the namespace requires:

- the values of `medium`, `locked` and the protocol of a discussion;
- the form of a show GUID;
- the presence of required values;
- `https` for all addresses. A funding link, a trailer, a license or a root post
  with `http` is an error. The profile and the picture of a person are optional,
  so they are left out of the feed with a warning. So are
  [chapters and transcripts](chapters-transcripts.md#https). Pages still use all
  of them. If the
  base URL of the site itself has `http`, trailers must be in S3 or have a
  `legacyURL` with `https`. `serve` does not require `https` of `local` files.

It does not measure lengths. The namespace recommends these limits, and an app
may cut a longer text. The feed always has the complete text.

| Text | Characters |
|---|---|
| Update frequency, person, trailer title, season name, funding text, license identifier, purpose of a text record | 128 |
| `episodeDisplay` | 32 |
| Value of a text record | 4000 |

## Show GUID

```yaml
guid: "5b1f3c8e-7d56-5c51-9f0b-0d6c0c1f7a11"
```

The [GUID](https://podcasting2.org/docs/podcast-namespace/tags/guid) identifies
the podcast in all directories, for its whole life. **Never change it**, also if
the domain, the feed address, the title or the path of the show changes.

It is a UUID of version 5. The podcast may already have one: look into its
current feed and search the [Podcast Index](https://podcastindex.org/). If there
is none, the page above explains how to make one from the feed address. The build
does not do that, because the result would change with the address.

The feed has the GUID as you wrote it. Two shows of a site cannot have the same
one, not even in different letter case. It is independent of the
[GUIDs of episodes](feeds.md#guid).

## Medium

`medium` is `podcast`, `music`, `audiobook`, `newsletter`, `blog` or `course`,
in lower case. Without it, apps assume `podcast`.

Not supported are `video` and `film`, because this module publishes audio only,
and `publisher`, `mixed` and the list forms such as `podcastL`, because such
feeds consist of references to other feeds.

## Lock

```yaml
locked: "yes"
```

```yaml
locked:
  value: "no"
  owner: feeds@example.org
```

`yes` asks other hosting platforms not to import the feed. `no` permits it. If
the field is missing, the feed says nothing. `true` and `false` mean the same as
`yes` and `no`, because an unquoted word can be read as either.

The `owner` is an email address with which a platform can check who owns the
feed. It is **public**, with either value. The build never takes it from
`podcast.owner`. Leave it out if you do not want to publish an address.

## Update frequency

`updateFrequency` is plain text, such as `Sporadically` or `Every other Monday`.
The attributes `rrule`, `dtstart` and `complete` are not supported, and nothing
is derived from the text.

## Funding and text records

A show and an episode can have any number of both. An episode does not repeat
those of its show.

```yaml
funding:
  - url: https://support.example.com/my-show
    text: Support the show
txt:
  - purpose: verify
    value: "0012345"
  - value: any other text
```

`url` and `text` of a funding link are required. The module does not process
payments. It does not show the links on pages.

The `value` of a text record is written exactly, with leading zeros and spaces.
Quote it: a number is an error, because YAML has already changed it. The
`purpose` depends on the service; common ones are listed in the
[definition](https://podcasting2.org/docs/podcast-namespace/tags/txt). Remove a
verification code when the service no longer needs it.

## People

The feed has one `podcast:person` for each [credit](authoring.md#credit), that is
for each combination of person, role and group, in the written order. So a person
with three roles appears three times. Two person IDs with the same name stay two
people.

Credits of one person that mean the same to an app appear once, as first written:
letter case makes no difference in roles and groups, and a credit without a group
is the same as one with the group `cast`. This applies to the feed only, not to
pages.

| Part | Source |
|---|---|
| Name | `names` in the language of the primary page of the show or episode, or else `name` |
| `role`, `group` | As written in the credit, never translated |
| `img` | Address of the `avatar` |
| `href` | `url` of the person |

**An episode with credits replaces the list of the show.** Apps then show only
the people of the episode. So credit everyone whom you want to see there, also the
regular hosts. An episode without credits has no list, and apps use that of the
show. The build does not merge the two.

Roles and groups should be those of the
[Podcast Taxonomy](https://github.com/Podcastindex-org/podcast-namespace/blob/main/taxonomy-en.json).
Its groups are Creative Direction, Cast, Writing, Audio Production, Audio
Post-Production, Administration, Visuals, Community, Misc., Video Production and
Video Post-Production.

```yaml
credits:
  - person: ada
    group: Cast
    roles: [Host]
  - person: brook
    group: Audio Post-Production
    roles: [Audio Editor, Composer]
```

This is a recommendation. Free text, such as the group `crew`, is written to the
feed as it is, and an app may ignore it. **Without a `group`, apps assume `cast`.**
The build does not add a group, so state one for everybody else.

## Numbers

`season` and `episode` are written both as iTunes tags and as `podcast:season`
and `podcast:episode`. An episode without a number has neither. Numbers are whole:
`1.5` is an error and is not rounded.

0 is a number too, for example for a season of specials. It is written to the
`podcast` tags, also as the `season` of a trailer. The iTunes tags are left out
for 0, because Apple asks for a non-zero integer.

Two texts are for the `podcast` tags only:

- `episodeDisplay` of an episode, such as `Ch. 3`. Apps may show it instead of the
  number. It needs `episode`.
- The names in `seasons` of the show. Every episode of the season gets its name.

```yaml
seasons:
  - number: 1
    name: Beginnings
```

## Trailers

A trailer in `trailers` introduces the show or one season. There are two forms:

```yaml
trailers:
  # The audio of an episode of this show.
  - episode: intro
  # Audio that is not an episode.
  - id: season-two
    title: Coming in season two
    date: 2024-04-10T09:00:00+02:00
    season: 2
    audio: my-show/teaser.mp3
```

| Field | With `episode` | Without |
|---|---|---|
| `id` | not allowed | required, unique among the trailers of the show |
| `title` | that of the episode, unless stated | required |
| `date` | that of the episode | required, with a UTC offset |
| `season` | that of the episode, unless stated | optional |
| `audio` | that of the episode | required, an [asset](assets.md) |

Address, size and type come from the inventory, as for an
[enclosure](feeds.md#enclosures).

- A trailer adds no item. An episode that a trailer refers to stays an item with
  its GUID, and its `episodeType` does not change. Nor does `episodeType: trailer`
  create a `podcast:trailer`.
- The ID must belong to an episode of the same show that is part of the build. A
  reference to a draft, a scheduled or an expired episode is an error in
  production, so nothing is published through it. The build therefore also fails
  as soon as a referenced episode has expired.
- The `id` names the audio in the [inventory](assets.md#the-five-values). Keep it
  when you change the order, the title or the file. It never reaches the feed.
- To use one file for an episode and a trailer, refer to the episode.
- The same audio may appear for several seasons, but not twice for the same one.
- A trailer with audio of its own is public with the next build, whatever its
  `date` is. It is not shown on pages.
- Apps choose the most recent `date`, not the first entry.

## Licenses

A license in `data/podcasts/licenses` appears in feeds only if it has an
`identifier`. The ID and the `name` are for the site and never reach the feed.

```yaml
cc-by-4-0:
  name: CC BY 4.0
  identifier: cc-by-4.0
  url: https://creativecommons.org/licenses/by/4.0/
house-rules:
  name: Our own terms
  identifier: example-terms-1
  url: https://podcast.example.org/terms/
internal-note:
  name: Ask us                 # on pages only
```

- The namespace [lists](https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/examples/license/licenses.json)
  `arr` (all rights reserved), `cc-by-4.0`, `cc-by-nc-4.0`, `cc-by-nc-nd-4.0` and
  `pod-v4v-1.0`. They are written in lower case, and `url` is optional.
- Any other identifier is a custom license. It is written as it is and needs the
  `url` of its public text. This includes other Creative Commons licenses, such
  as `cc-by-sa-4.0`.
- Whitespace around an identifier is an error, also in [`terms`](#exceptions).

### Which episodes are covered

An app may apply a license of the channel to every episode. So:

| Case | Channel | Items |
|---|---|---|
| The show and every episode declare the same license | has it | have none |
| An episode has another license, none (`optOut`) or one without identifier | has none | each covered episode has its own |

"Every episode" means those in the feed. The place can therefore change when you
publish an episode. An independent trailer has no license tag of its own.

### Exceptions

The tag cannot say that a part is not covered. If a license choice has
`exceptions`, the feed therefore does not declare the license. If the license has
an `identifier`, the build prints a warning about that. To declare something,
publish a text that states the exceptions, and name it in `terms`:

```yaml
license:
  id: cc-by-4-0
  exceptions: The theme music is not covered.
  terms:
    identifier: example-show-terms-1
    url: https://podcast.example.org/terms/show-1.html
```

The feed then has this identifier and address instead of `cc-by-4.0`. The
identifier must not be one of the listed licenses. The build
cannot check what the text says.

Pages always show the license with its attribution and exceptions. The tag has no
place for an attribution, so that text is on pages only.

## Discussion

```yaml
discussion:
  protocol: activitypub
  rootURI: https://social.example.net/users/example/statuses/1
  url: https://social.example.net/@example/1
```

With `protocol: activitypub`, the feed has a `podcast:socialInteract` whose `uri`
is the `rootURI`. Apps read the comments below that post.

- `rootURI` must be the first post of the thread, not a profile. The build cannot
  see the difference.
- `url` is for the browser and never reaches the feed.
- `activitypub` is the only supported protocol. Without `protocol`, there is no
  tag, whatever the `rootURI` looks like. It stays on the page.

## Move an existing podcast

A show that comes from another platform, with its old identity:

```yaml
---
title: Long Talks
type: podcast-show
podcast:
  id: talks
  guid: "3c7a9d10-24be-5f68-a1c3-5e8b7d20f946"  # from the old feed
  locked:
    value: "no"                                 # until the move is done
    owner: feeds@example.org
  updateFrequency: Sporadically
  txt:
    - purpose: verify
      value: "0099-0012"                        # from the new directory
  license:
    id: cc-by-4-0
  seasons:
    - number: 1
      name: The first year
  trailers:                                     # three episodes of the old feed
    - episode: trailer-1
    - episode: trailer-2
    - episode: trailer-3
      season: 3
  credits:
    - person: ada
      group: Cast
      roles: [Host]
---
```

One of the trailers, still an ordinary episode:

```yaml
---
title: Season one is coming
type: podcast-episode
date: 2019-07-01T18:00:00+00:00
podcast:
  id: trailer-1
  guid: {value: "https://old.example.net/?p=11", isPermaLink: false}
  episodeType: trailer
  audio:
    source: talks/trailer-1.mp3
    legacyURL: https://old.example.net/audio/trailer-1.mp3
  credits:                                      # replaces the list of the show
    - person: ada
      group: Cast
      roles: [Host]
    - person: brook
      group: Audio Post-Production
      roles: [Audio Editor]
---
```

For old show notes, subtitles and chapters, see
[chapters and transcripts](chapters-transcripts.md#move-from-an-old-podcast).

The feed has as many items as before, with their GUIDs. A `legacyURL` with `http`
is fine for an enclosure, but not for a trailer.

Do not fill these fields with data that only looks similar: the ID of a show in a
directory is not a verification code, and a link to a profile is not a
discussion.

## Not supported

These tags appear in older proposals and feeds, but not in the current namespace:

| Tag | What to do |
|---|---|
| `podcast:comments` | Use `discussion` if the thread is on ActivityPub. |
| `podcast:social` | Profiles in `social` are shown on pages. |
| `podcast:id` | IDs of other services are not published in the feed. Links in `platforms` are shown on pages. |

The build never turns their contents into another tag. The other tags of the
namespace, such as `podcast:value`, are not supported either.

## After an update of this module

Feeds that were made before these tags existed get:

- `podcast:person`, `podcast:season` and `podcast:episode` from existing `credits`
  and numbers. Look at the credits of your episodes, because they
  [replace those of the show](#people), and add missing groups;
- `podcast:guid` from an existing `guid` of the show. It must be a
  UUID of version 5 now, and the build fails with any other value. Remove such a
  value. It was never in a feed, only on the page of the show.

Control characters in names, roles and groups of credited people are an error now,
because XML cannot represent them.

Feeds that were made before chapters and transcripts were in them change too:

- Episodes with `chapters` or `transcripts` get `podcast:chapters` and
  `podcast:transcript`.
- A show with `inlineChapters: auto` now gets a
  [chapter list](chapters-transcripts.md#inline-chapters) in the text of its
  items. Set `manual` on every episode whose text has its own timestamps.
- The files are now [checked](chapters-transcripts.md#checks). A broken file, or
  a time after the `duration`, stops the build.
- Two transcripts whose languages differ only by letter case, with the same
  format, are an error now.

Items, their GUIDs, enclosures and iTunes tags do not change, apart from the
chapter list in the text.
