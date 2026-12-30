package content

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The user part of a Fediverse handle.
var handleUserPattern = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]*[A-Za-z0-9_])?$`)

// fediverse checks the account of a show. Nothing is repaired or completed: a
// guess could lead listeners to somebody else.
func (r *resolver) fediverse(owner string, f *Fediverse) *Fediverse {
	if f == nil {
		return nil
	}
	switch {
	case f.Handle == "":
		r.problems.Add(owner, "podcast.fediverse.handle", "is required")
	case !isHandle(f.Handle):
		r.problems.Add(owner, "podcast.fediverse.handle", "must be a complete handle, as in @show@social.example.net")
	}
	if f.Profile == "" {
		r.problems.Add(owner, "podcast.fediverse.profile", "is required")
	}
	r.checkURL(owner, "podcast.fediverse.profile", f.Profile)
	return f
}

// isHandle reports whether s is "@user@host", where the host has a dot and may
// have a port.
func isHandle(s string) bool {
	rest, at := strings.CutPrefix(s, "@")
	user, server, separated := strings.Cut(rest, "@")
	host, port, hasPort := strings.Cut(server, ":")
	return at && separated && handleUserPattern.MatchString(user) &&
		strings.Contains(host, ".") && isHostName(host) && (!hasPort || isPort(port))
}

// pageSet returns where the show keeps its companion pages of a type.
func (s *Show) pageSet(pageType string) **PageSet {
	switch pageType {
	case ArchivePageType:
		return &s.Archive
	case LinksPageType:
		return &s.Links
	}
	return &s.Follow
}

// readCompanions attaches the archive, links and follow pages to their shows.
// The site chooses their paths and titles. A page belongs to a show as an
// episode does, and a show has at most one page of each type per language.
func (r *resolver) readCompanions() {
	var pages []*SourcePage
	translated := map[[2]string][]*SourcePage{} // by type and translation key
	for i := range r.src.Pages {
		p := &r.src.Pages[i]
		switch {
		case !p.isCompanion():
		case p.Kind != "page" && p.Kind != "section":
			r.problems.Add(p.name(), "type", "a page of type %q must be a regular page or a section", p.Type)
		case p.url() != "": // otherwise already reported
			pages = append(pages, p)
			key := [2]string{p.Type, p.TranslationKey}
			translated[key] = append(translated[key], p)
		}
	}
	names := map[[3]string]string{} // by show, type and language
	for _, p := range pages {
		shows := r.owningShows(p, translated[[2]string{p.Type, p.TranslationKey}])
		if len(shows) == 0 {
			r.problems.Add(p.name(), "", "a page of type %q must be below a section with type %q", p.Type, ShowPageType)
			continue
		}
		if len(shows) > 1 {
			r.problems.Add(p.name(), "", "it is not clear which show this page belongs to: %q; translate the _index.md of its show into the language %q", shows, p.Language)
			continue
		}
		show := &r.result.Catalog.Shows[slices.IndexFunc(r.result.Catalog.Shows, func(s Show) bool { return s.ID == shows[0] })]
		key := [3]string{show.ID, p.Type, p.Language}
		if other, ok := names[key]; ok {
			r.problems.Add(p.name(), "type", "show %q can have only one page of type %q in a language, and %s already is one", show.ID, p.Type, other)
			continue
		}
		names[key] = p.name()
		if p.Type == FollowPageType && show.Fediverse == nil && !r.unreadable[show.ID] {
			r.problems.Add(p.name(), "type", "show %q has no podcast.fediverse, so this page would be empty; add it to the _index.md of the show, or remove the page", show.ID)
		}
		set := show.pageSet(p.Type)
		if *set == nil {
			*set = &PageSet{Pages: map[string]Page{}}
		}
		(*set).Pages[p.Language] = Page{Path: p.Path, URL: p.url(), Title: p.Title}
		r.result.Catalog.Pages[p.key()] = PageRef{Show: show.ID, Digest: p.Digest}
	}
	for i := range r.result.Catalog.Shows {
		show := &r.result.Catalog.Shows[i]
		for _, set := range []*PageSet{show.Archive, show.Links, show.Follow} {
			if set != nil {
				set.PrimaryLanguage = r.primaryLanguage(set.Pages)
			}
		}
	}
}

// primaryLanguage is that of the default language if there is a page in it, and
// else the first language of the site that has one.
func (r *resolver) primaryLanguage(pages map[string]Page) string {
	if _, ok := pages[r.defaultLanguage()]; ok {
		return r.defaultLanguage()
	}
	return slices.MinFunc(slices.Collect(maps.Keys(pages)), func(a, b string) int {
		return r.languageIndex(a) - r.languageIndex(b)
	})
}
