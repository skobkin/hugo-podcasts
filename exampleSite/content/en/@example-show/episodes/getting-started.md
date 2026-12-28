---
title: Getting started
type: podcast-episode
date: 2024-03-01T09:00:00+01:00
# This page used to be called "pilot". The alias keeps the old address working.
aliases: ["/@example-show/episodes/pilot/"]
podcast:
  id: pilot
  # Subscribers know the episode by its first address. Never change the GUID.
  guid: "https://site.example.org/radio/@example-show/episodes/pilot/"
  season: 1
  episode: 1
  duration: 1
  explicit: false
  audio:
    source: example-show/pilot.mp3
    mode: s3
    # Kept as published, so that existing downloads are not repeated.
    legacyURL: https://site.example.org/radio/audio/old-name.mp3
  chapters: chapters/pilot.json
  # The timestamps in the text are written by hand, and the show has "auto".
  inlineChapters: manual
  transcripts:
    - source: texts/pilot.en.srt
      language: en
      # A migrated SRT with times, so apps may show it as captions.
      rel: captions
    - source: texts/pilot.ru.srt
      language: ru
  credits:
    - person: ada
      group: cast
      roles: [host]
    - person: ada
      group: crew
      roles: [composer]
    - person: casey
      group: cast
      roles: [guest]
  license:
    id: cc-by-4-0
    attribution: Example Studio and guests
    exceptions: The theme music is not covered.
    # The feed names these terms instead of a license that would also cover the
    # music.
    terms:
      identifier: example-show-terms-1
      url: https://site.example.org/terms/example-show-1.html
  discussion:
    # States that the root URI is a post on ActivityPub.
    protocol: activitypub
    rootURI: https://social.example.net/@exampleshow/1
    url: https://social.example.net/web/threads?id=1&view=full
---
The first episode, published under another name.

- 00:00 Welcome
- 00:01 Our other show, [Field Notes](../../../field-notes/) & goodbye
