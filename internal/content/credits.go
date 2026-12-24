package content

import (
	"maps"
	"slices"
)

// contributors groups all credits by person in one pass. Shows and episodes keep
// their order, and the credits of each keep theirs.
func contributors(shows []Show) []Contributor {
	people := map[string]*Contributor{}
	for _, show := range shows {
		in := func(person string) *Appearances {
			c := people[person]
			if c == nil {
				c = &Contributor{Person: person}
				people[person] = c
			}
			if n := len(c.Shows); n == 0 || c.Shows[n-1].Show != show.ID {
				c.Shows = append(c.Shows, Appearances{Show: show.ID})
			}
			return &c.Shows[len(c.Shows)-1]
		}
		for _, credit := range show.Credits {
			a := in(credit.Person)
			a.Credits = append(a.Credits, credit)
		}
		for _, e := range show.Episodes {
			for _, credit := range e.Credits {
				a := in(credit.Person)
				if n := len(a.Episodes); n == 0 || a.Episodes[n-1].Episode != e.ID {
					a.Episodes = append(a.Episodes, EpisodeAppearance{Episode: e.ID})
				}
				last := &a.Episodes[len(a.Episodes)-1]
				last.Credits = append(last.Credits, credit)
			}
		}
	}
	var out []Contributor
	for _, id := range slices.Sorted(maps.Keys(people)) {
		out = append(out, *people[id])
	}
	return out
}

// readCreditsIndex finds the pages that list all contributors. The site chooses
// their paths and titles. Each language can have one, so that it is clear where
// credits link to.
func (r *resolver) readCreditsIndex() {
	index := &CreditsIndex{Pages: map[string]Page{}}
	names := map[string]string{} // by language
	for i := range r.src.Pages {
		p := &r.src.Pages[i]
		if p.Type != CreditsPageType {
			continue
		}
		if p.Kind != "page" && p.Kind != "section" {
			r.problems.Add(p.name(), "type", "the credits index must be a regular page or a section")
			continue
		}
		if other, ok := names[p.Language]; ok {
			r.problems.Add(p.name(), "type", "a language can have only one credits index, and %s already is one", other)
			continue
		}
		names[p.Language] = p.name()
		index.Pages[p.Language] = Page{Path: p.Path, URL: p.url(), Title: p.Title}
		r.result.Catalog.Pages[p.key()] = PageRef{Digest: p.Digest}
	}
	if len(index.Pages) == 0 {
		return
	}
	index.PrimaryLanguage = r.defaultLanguage()
	if _, ok := index.Pages[index.PrimaryLanguage]; !ok {
		index.PrimaryLanguage = slices.MinFunc(slices.Collect(maps.Keys(index.Pages)), func(a, b string) int {
			return r.languageIndex(a) - r.languageIndex(b)
		})
	}
	r.result.Catalog.CreditsIndex = index
}
