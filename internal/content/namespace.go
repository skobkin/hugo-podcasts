package content

import (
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
		case s.Number == nil || *s.Number < 0:
			r.problems.Add(owner, field+".number", "is required and cannot be negative")
		case seen[*s.Number]:
			r.problems.Add(owner, field+".number", "season %d already has a name", *s.Number)
		default:
			seen[*s.Number] = true
		}
		r.requiredText(owner, field+".name", s.Name)
	}
}

// readTrailers comes after the episodes, because a trailer can refer to one.
func (r *resolver) readTrailers() {
	shows := r.result.Catalog.Shows
	for i := range shows {
		show := &shows[i]
		ids := map[string]int{}
		for n, f := range r.showFields[show.ID].Trailers {
			owner, field := r.showOwners[show.ID], listField("podcast.trailers", n)
			r.optionalText(owner, field+".title", f.Title)
			if f.Season != nil && *f.Season < 0 {
				r.problems.Add(owner, field+".season", "cannot be negative; omit the field if it does not apply")
			}
			t := Trailer{Title: f.Title, Season: f.Season}
			if f.Episode != "" {
				r.referredTrailer(owner, field, show, f, &t)
			} else {
				r.ownTrailer(owner, field, show, f, &t)
				if first, ok := ids[f.ID]; ok && f.ID != "" {
					r.problems.Add(owner, field+".id", "is already used by %s", listField("podcast.trailers", first))
				} else {
					ids[f.ID] = n
				}
			}
			show.Trailers = append(show.Trailers, t)
		}
	}
}

// referredTrailer takes everything that is not stated from an episode. The audio
// stays that of the episode, so the inventory has it once. No message repeats the
// reference: it may be an address with a signature, or the name of a draft.
func (r *resolver) referredTrailer(owner, field string, show *Show, f trailerField, t *Trailer) {
	if f.Audio != nil || f.Date != "" {
		r.problems.Add(owner, field, "takes audio and date from the episode; remove them, or remove episode")
	}
	if f.ID != "" {
		r.problems.Add(owner, field+".id", "is only for a trailer with audio of its own; remove it, or remove episode")
	}
	if !idPattern.MatchString(f.Episode) {
		r.problems.Add(owner, field+".episode", "is not the ID of an episode; %s", idRule)
		return
	}
	has := func(e Episode) bool { return e.ID == f.Episode }
	i := slices.IndexFunc(show.Episodes, has)
	if i < 0 {
		for _, other := range r.result.Catalog.Shows {
			if slices.ContainsFunc(other.Episodes, has) {
				r.problems.Add(owner, field+".episode", "is an episode of show %q; a trailer of show %q can refer only to its own episodes", other.ID, show.ID)
				return
			}
		}
		r.problems.Add(owner, field+".episode", "show %q has no such episode in this build; check the ID and whether the episode is a draft, scheduled or expired", show.ID)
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

// ownTrailer names the audio after the ID of the trailer, because its position in
// the list changes when others are added, removed or moved.
func (r *resolver) ownTrailer(owner, field string, show *Show, f trailerField, t *Trailer) {
	if f.ID == "" {
		r.problems.Add(owner, field+".id", "is required, unless the trailer refers to an episode; choose one that no other trailer of the show has, and keep it")
	} else if !idPattern.MatchString(f.ID) {
		r.problems.Add(owner, field+".id", "%s", idRule)
	}
	if f.Title == "" {
		r.problems.Add(owner, field+".title", "is required, unless the trailer refers to an episode")
	}
	if f.Audio == nil {
		r.problems.Add(owner, field+".audio", "is required, unless the trailer refers to an episode")
	}
	t.Audio = r.asset(owner, field+".audio", "show/"+show.ID, "trailer/"+f.ID, media.Audio, "", f.Audio)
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
	if listed, ok := r.identifier(owner, "identifier", l.Identifier); ok {
		l.Identifier = listed
	} else if l.URL == "" {
		r.problems.Add(owner, "url", "is required, because the identifier is not one of the listed licenses (%s)", strings.Join(listedLicenses, ", "))
	}
	if l.URL != "" {
		r.checkSecureURL(owner, "url", l.URL)
	}
}

// identifier checks the public name of a license or of terms. If it is a listed
// one, it also returns how the namespace writes it. A name with whitespace around
// it is an error, but still recognized, so that it cannot pass for a custom one.
func (r *resolver) identifier(owner, field, value string) (listed string, ok bool) {
	r.requiredText(owner, field, value)
	name := trimBlank(value)
	if name != "" && name != value {
		r.problems.Add(owner, field, "starts or ends with whitespace or an invisible character; remove it")
	}
	name = strings.ToLower(name)
	return name, slices.Contains(listedLicenses, name)
}

// declaration returns what a feed may say about a license. A feed cannot express
// exceptions, so the license itself would claim too much there. Only terms that
// state the exceptions can stand for it.
func (r *resolver) declaration(owner, field string, choice *LicenseChoice, l *licenseFields) *LicenseTerms {
	if t := choice.Terms; t != nil {
		if IsBlank(choice.Exceptions) {
			r.problems.Add(owner, field+".terms", "is only for a license with exceptions; without them, set identifier and url of the license in data/podcasts/licenses")
		}
		if _, ok := r.identifier(owner, field+".terms.identifier", t.Identifier); ok {
			r.problems.Add(owner, field+".terms.identifier", "is the name of a public license, which does not state your exceptions; choose a name of your own")
		}
		r.checkSecureURL(owner, field+".terms.url", t.URL)
		return t
	}
	if l.Identifier == "" {
		return nil
	}
	if !IsBlank(choice.Exceptions) {
		r.result.Warnings.Add(owner, field+".exceptions", "the feed cannot state exceptions, so it does not declare this license; to declare it, add terms with the identifier and url of a public text that states them")
		return nil
	}
	return &LicenseTerms{Identifier: l.Identifier, URL: l.URL}
}
