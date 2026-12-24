package content

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// This file resolves the fields that exist for the Podcast Namespace only:
// https://podcasting2.org/docs/podcast-namespace. Nothing here is derived from
// other fields, and nothing is requested from the network. Messages do not repeat
// addresses, codes and other values that may be in the wrong place.

// ActivityPub is the only supported protocol of a discussion.
const ActivityPub = "activitypub"

// mediums are the values of podcast:medium for a feed with audio episodes. The
// others describe video, or feeds that consist of references to other feeds.
var mediums = []string{"podcast", "music", "audiobook", "newsletter", "blog", "course"}

// listedLicenses are the short names in the license list of the namespace, in
// lower case. A name that is not here is a custom license.
var listedLicenses = []string{"arr", "cc-by-4.0", "cc-by-nc-4.0", "cc-by-nc-nd-4.0", "pod-v4v-1.0"}

var uuid5Pattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-5[0-9A-Fa-f]{3}-[89ABab][0-9A-Fa-f]{3}-[0-9A-Fa-f]{12}$`)

func (r *resolver) locked(owner string, f *lockedField) *Locked {
	if f == nil {
		return nil
	}
	if f.Value == "" {
		r.problems.Add(owner, "podcast.locked", `needs the value "yes" or "no"; omit the field to state nothing`)
	}
	if f.Owner != "" {
		if a, err := mail.ParseAddress(f.Owner); err != nil || a.Address != f.Owner {
			r.problems.Add(owner, "podcast.locked.owner", "must be an email address without a name")
		}
		r.checkText(owner, "podcast.locked.owner", f.Owner)
	}
	return &Locked{Value: string(f.Value), Owner: f.Owner}
}

func (r *resolver) txt(owner string, records []Txt) []Txt {
	for i, t := range records {
		field := listField("podcast.txt", i)
		r.requiredText(owner, field+".value", t.Value)
		r.optionalText(owner, field+".purpose", t.Purpose)
	}
	return records
}

func (r *resolver) funding(owner string, links []Funding) []Funding {
	for i, l := range links {
		field := listField("podcast.funding", i)
		r.requiredText(owner, field+".text", l.Text)
		r.checkSecureURL(owner, field+".url", l.URL)
	}
	return links
}

func (r *resolver) checkSeasons(owner string, seasons []seasonField) {
	seen := map[int]bool{}
	for i, s := range seasons {
		field := listField("podcast.seasons", i)
		switch {
		case s.Number < 1:
			r.problems.Add(owner, field+".number", "is required and must be greater than zero")
		case seen[s.Number]:
			r.problems.Add(owner, field+".number", "season %d already has a name", s.Number)
		}
		seen[s.Number] = true
		r.requiredText(owner, field+".name", s.Name)
	}
}

// readTrailers comes after the episodes, because a trailer can refer to one.
func (r *resolver) readTrailers() {
	shows := r.result.Catalog.Shows
	for i := range shows {
		show := &shows[i]
		for n, f := range r.showFields[show.ID].Trailers {
			owner, field := r.showOwners[show.ID], listField("podcast.trailers", n)
			r.optionalText(owner, field+".title", f.Title)
			if f.Season != nil && *f.Season < 1 {
				r.problems.Add(owner, field+".season", "must be greater than zero; omit the field if it does not apply")
			}
			t := Trailer{Title: f.Title, Season: f.Season, Episode: f.Episode}
			if f.Episode != "" {
				r.referredTrailer(owner, field, show, f, &t)
			} else {
				r.ownTrailer(owner, field, show, n, f, &t)
			}
			show.Trailers = append(show.Trailers, t)
		}
	}
}

// referredTrailer takes everything that is not stated from an episode. The audio
// stays that of the episode, so the inventory has it once.
func (r *resolver) referredTrailer(owner, field string, show *Show, f trailerField, t *Trailer) {
	if f.Audio != nil || f.Date != "" {
		r.problems.Add(owner, field, "takes audio and date from the episode; remove them, or remove episode")
	}
	has := func(e Episode) bool { return e.ID == f.Episode }
	i := slices.IndexFunc(show.Episodes, has)
	if i < 0 {
		for _, other := range r.result.Catalog.Shows {
			if slices.ContainsFunc(other.Episodes, has) {
				r.problems.Add(owner, field+".episode", "episode %q belongs to show %q; a trailer can refer only to an episode of its own show", f.Episode, other.ID)
				return
			}
		}
		r.problems.Add(owner, field+".episode", "this build has no episode %q of the show; check the ID and whether the episode is a draft, scheduled or expired", f.Episode)
		return
	}
	e := &show.Episodes[i]
	t.Audio, t.PublishedAt = e.Audio, e.PublishedAt
	if t.Title == "" {
		t.Title = e.Pages[e.PrimaryLanguage].Title
	}
	if t.Season == nil {
		t.Season = e.Season
	}
}

func (r *resolver) ownTrailer(owner, field string, show *Show, n int, f trailerField, t *Trailer) {
	if f.Title == "" {
		r.problems.Add(owner, field+".title", "is required, unless the trailer refers to an episode")
	}
	if f.Audio == nil {
		r.problems.Add(owner, field+".audio", "is required, unless the trailer refers to an episode")
	}
	t.Audio = r.asset(owner, field+".audio", "show/"+show.ID, fmt.Sprintf("trailer/%d", n), media.Audio, "", f.Audio)
	date, err := time.Parse(time.RFC3339, f.Date)
	if err != nil {
		r.problems.Add(owner, field+".date", "is required and must have a time and a UTC offset, as in 2024-02-01T09:00:00+01:00")
	}
	t.PublishedAt = date
}

// checkDiscussionProtocol accepts a statement by the author only. Neither the
// scheme nor the look of an address says which protocol its server speaks.
func (r *resolver) checkDiscussionProtocol(owner string, d *Discussion) {
	switch {
	case d.Protocol == "":
	case d.Protocol != ActivityPub:
		r.problems.Add(owner, "podcast.discussion.protocol", "only %q is supported; omit the field for any other discussion", ActivityPub)
	case d.RootURI == "":
		r.problems.Add(owner, "podcast.discussion.rootURI", "is required with a protocol: the address of the root post itself, not of a profile")
	default:
		r.checkSecureURL(owner, "podcast.discussion.rootURI", d.RootURI)
	}
}

// checkIdentifier validates the public name of a license in the site data and
// writes a listed one as the namespace wants it. Without a name, the license is
// for pages only.
func (r *resolver) checkIdentifier(owner string, l *licenseFields) {
	if l.Identifier == "" {
		return
	}
	r.requiredText(owner, "identifier", l.Identifier)
	if listed, ok := listedLicense(l.Identifier); ok {
		l.Identifier = listed
	} else if l.URL == "" {
		r.problems.Add(owner, "url", "is required, because the identifier is not one of the listed licenses (%s)", strings.Join(listedLicenses, ", "))
	}
	if l.URL != "" {
		r.checkSecureURL(owner, "url", l.URL)
	}
}

func listedLicense(identifier string) (string, bool) {
	lower := strings.ToLower(identifier)
	return lower, slices.Contains(listedLicenses, lower)
}

// declaration returns what a feed may say about a license. A feed cannot express
// exceptions, so the license itself would claim too much there. Only terms that
// state the exceptions can stand for it.
func (r *resolver) declaration(owner, field string, choice *LicenseChoice, l *licenseFields) *LicenseTerms {
	if t := choice.Terms; t != nil {
		if isBlank(choice.Exceptions) {
			r.problems.Add(owner, field+".terms", "is only for a license with exceptions; without them, set identifier and url of the license in data/podcasts/licenses")
		}
		r.requiredText(owner, field+".terms.identifier", t.Identifier)
		if _, ok := listedLicense(t.Identifier); ok {
			r.problems.Add(owner, field+".terms.identifier", "is the name of a public license, which does not state your exceptions; choose a name of your own")
		}
		r.checkSecureURL(owner, field+".terms.url", t.URL)
		return t
	}
	if l.Identifier == "" {
		return nil
	}
	if !isBlank(choice.Exceptions) {
		r.result.Warnings.Add(owner, field+".exceptions", "the feed cannot state exceptions, so it does not declare this license; to declare it, add terms with the identifier and url of a public text that states them")
		return nil
	}
	return &LicenseTerms{Identifier: l.Identifier, URL: l.URL}
}
