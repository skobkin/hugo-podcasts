package feed

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// This file fills the elements of the podcast namespace. The namespace requires
// HTTPS for every address in them. An optional address without it is left out
// with a warning, because the pages of the site can still use it.

// describe adds what the namespace says about a show, except its license.
func (b *builder) describe(show *content.Show, c *channel) {
	c.ShowGUID, c.Medium, c.UpdateFrequency = show.GUID, show.Medium, show.UpdateFrequency
	if l := show.Locked; l != nil {
		c.Locked = &locked{Value: l.Value, Owner: l.Owner}
	}
	c.Persons = b.persons(show.Credits, show.PrimaryLanguage)
	c.Funding, c.Txt = fundingLinks(show.Funding), txtRecords(show.Txt)
	c.Trailers = b.trailers(show)
}

func (b *builder) describeItem(show *content.Show, e *content.Episode, out *item) {
	if e.Season != nil {
		out.PodcastSeason = &seasonNumber{Number: *e.Season, Name: e.SeasonName}
	}
	if e.Episode != nil {
		out.PodcastEpisode = &episodeNumber{Number: *e.Episode, Display: e.EpisodeDisplay}
	}
	out.Persons = b.persons(e.Credits, e.PrimaryLanguage)
	out.Funding, out.Txt = fundingLinks(e.Funding), txtRecords(e.Txt)
	if d := e.Discussion; d != nil && d.Protocol != "" {
		out.Discussion = &socialInteract{Protocol: d.Protocol, URI: d.RootURI}
	}
	owner := owned(show, e)
	if address := b.secureAsset(owner, "podcast.chapters", "podcast:chapters", e.Chapters); address != "" {
		out.Chapters = &chaptersFile{URL: address, Type: b.assets[e.Chapters].MIMEType}
	}
	for i, t := range e.Transcripts {
		field := fmt.Sprintf("podcast.transcripts[%d]", i)
		if address := b.secureAsset(owner, field, "podcast:transcript", t.Asset); address != "" {
			out.Transcripts = append(out.Transcripts, transcript{
				URL: address, Type: b.assets[t.Asset].MIMEType, Language: t.Language, Rel: t.Rel,
			})
		}
	}
}

// persons writes one element for each combination of person, group and role, in
// the written order. Letter case makes no difference in the last two, and no group
// means the group "cast". The first form stands for all that mean the same.
func (b *builder) persons(credits []content.Credit, language string) []person {
	var out []person
	for i, c := range credits {
		if slices.ContainsFunc(credits[:i], func(d content.Credit) bool {
			return d.Person == c.Person && strings.EqualFold(groupOf(d), groupOf(c)) && strings.EqualFold(d.Role, c.Role)
		}) {
			continue
		}
		p := b.Catalog.People[c.Person]
		owner := fmt.Sprintf("data/podcasts/people %q", c.Person)
		out = append(out, person{
			Name: p.NameIn(language), Role: c.Role, Group: c.Group,
			Img:  b.secureAsset(owner, "avatar", "podcast:person", p.Avatar),
			Href: b.secure(owner, "url", "podcast:person", p.URL, false),
		})
	}
	return out
}

// groupOf returns the group that a reader of the feed assumes for a credit.
func groupOf(c content.Credit) string { return cmp.Or(c.Group, "cast") }

// secure returns an optional address, or "" if the namespace does not allow it.
// The development server has no HTTPS, and its feeds are not published.
func (b *builder) secure(owner, field, tag, address string, served bool) string {
	if address == "" || served || media.IsHTTPS(address) {
		return address
	}
	b.warnings.Add(owner, field, "does not use https, which the podcast namespace requires, so %s leaves it out", tag)
	return ""
}

// secureAsset is secure for the address of an asset.
func (b *builder) secureAsset(owner, field, tag, ref string) string {
	return b.secure(owner, field, tag, b.url(ref), b.local(ref))
}

// local reports whether the development server answers for an asset.
func (b *builder) local(ref string) bool {
	return b.Serving && b.assets[ref].Mode == inventory.Local
}

func (b *builder) trailers(show *content.Show) []trailer {
	var out []trailer
	seen := map[string]bool{}
	for i, t := range show.Trailers {
		owner, field := fmt.Sprintf("show %q", show.ID), fmt.Sprintf("podcast.trailers[%d]", i)
		audio, address := b.assets[t.Audio], b.url(t.Audio)
		if !b.local(t.Audio) && !media.IsHTTPS(address) {
			b.problems.Add(owner, field, "the address of its audio does not use https, which the podcast namespace requires")
		}
		key, err := media.SameURLKey(address)
		if err != nil {
			b.problems.Add(owner, field, "%v", err)
		}
		if t.Season != nil {
			key = fmt.Sprintf("%d %s", *t.Season, key)
		}
		if seen[key] {
			b.problems.Add(owner, field, "repeats the audio and season of an earlier trailer; remove one of them")
		}
		seen[key] = true
		out = append(out, trailer{
			Title: t.Title, URL: address, PubDate: t.PublishedAt.Format(pubDate),
			Length: audio.Size, Type: audio.MIMEType, Season: t.Season,
		})
	}
	return out
}

func fundingLinks(links []content.Funding) []funding {
	var out []funding
	for _, l := range links {
		out = append(out, funding{Text: l.Text, URL: l.URL})
	}
	return out
}

func txtRecords(records []content.Txt) []txt {
	var out []txt
	for _, r := range records {
		out = append(out, txt{Value: r.Value, Purpose: r.Purpose})
	}
	return out
}

// sharedDeclaration returns the license of the show if it also holds for every
// episode in the feed. Otherwise the channel must not name a license, because an
// app would apply it to the episodes that it does not cover.
func sharedDeclaration(show *content.Show) *content.LicenseTerms {
	if show.License == nil || show.License.Declaration == nil {
		return nil
	}
	shared := show.License.Declaration
	for _, e := range show.Episodes {
		if e.License == nil || e.License.Declaration == nil || *e.License.Declaration != *shared {
			return nil
		}
	}
	return shared
}

func declared(t *content.LicenseTerms) *license {
	if t == nil {
		return nil
	}
	return &license{Identifier: t.Identifier, URL: t.URL}
}
