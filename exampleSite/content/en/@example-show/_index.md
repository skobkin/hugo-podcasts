---
title: The Example Show
type: podcast-show
podcast:
  id: example-show
  guid: "5b1f3c8e-7d56-5c51-9f0b-0d6c0c1f7a11"
  explicit: true
  showType: serial
  categories:
    - name: Technology
    - name: Society & Culture
      subcategories: [Documentary, Personal Journals]
  artwork: images/example-show-cover.png
  banner: images/example-show-banner.png
  author: Example Studio
  # For the follow instructions of the pages; the feed does not have it. The
  # handle and the profile are two statements, and their hosts may differ.
  fediverse:
    handle: "@example_show@social.example.net"
    profile: "https://www.example.net/@example_show"
  owner:
    name: Example Studio
    email: studio@example.org
  platforms:
    - name: Example Directory
      url: https://directory.example.com/shows/example-show
      platform: example-directory
    - name: Another player
      url: https://player.example.com/example-show
  social:
    - name: Example Social
      url: https://social.example.net/@exampleshow
  credits:
    - person: ada
      group: cast
      roles: [host, editor]
    - person: brook
      group: crew
      roles: [producer]
  inlineChapters: auto
  # Announced in the feed. Nothing is sent to it.
  hubs: ["https://hub.example.org/"]
  # The rest is for the Podcasting 2.0 tags of the feed. All of it is optional
  # and public.
  medium: podcast
  locked:
    value: "yes"
    owner: feeds@example.org
  updateFrequency: Sporadically
  txt:
    - purpose: verify
      value: "0012345"
  funding:
    - url: https://support.example.com/example-show
      text: Support the show
  seasons:
    - number: 1
      name: Beginnings
  trailers:
    - episode: intro
    # Not an episode, so it is in no list of episodes.
    - id: season-two
      title: Coming in season two
      date: 2024-04-10T09:00:00+02:00
      season: 2
      audio:
        source: example-show/teaser.mp3
        mode: s3
---
A show that does not exist, used to demonstrate the content model.
