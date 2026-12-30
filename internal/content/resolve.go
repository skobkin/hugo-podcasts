package content

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

const (
	defaultFeedPath  = "feed.xml"
	catalogFormat    = "podcastcatalog"
	settingsOwner    = "site configuration"
	settingsField    = "params.podcasts"
	personOwner      = "data/podcasts/people %q"
	licenseOwner     = "data/podcasts/licenses %q"
	sharedAssetOwner = "data/podcasts/assets %q"
	captions         = "captions" // the only supported relation of a transcript
)

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
	languagePattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)
)

// AssetUse is one selection of an asset by published content.
type AssetUse struct {
	Ref    string // stable reference, independent of paths and slugs
	Kind   media.Kind
	Format string // explicit format; empty means the file extension
	Asset  Asset
	UsedBy string // stable name of the user, for the inventory
	Owner  string // where the asset is declared, for diagnostics
	Field  string
}

// Result is everything that can be derived without looking at media files.
type Result struct {
	Catalog  Catalog
	Settings Settings
	Assets   []AssetUse
	Claims   []routes.Claim
	Warnings Problems
}

// Resolve validates a source document. On failure it returns Problems.
func Resolve(src *Source, preview bool) (*Result, error) {
	r := &resolver{
		src:      src,
		preview:  preview,
		people:   map[string]*personFields{},
		licenses: map[string]*licenseFields{},
		shared:   map[string]*Asset{},
		result: &Result{Catalog: Catalog{
			Schema:  CatalogSchema,
			Version: CatalogVersion,
			Profile: "production",
			BaseURL: src.BaseURL,
			Digest:  src.Digest,
			People:  map[string]Person{},
			Shows:   []Show{},
			Pages:   map[string]PageRef{},
		}},
	}
	if preview {
		r.result.Catalog.Profile = "preview"
	}
	r.readSite()
	r.readShows()
	r.readEpisodes()
	r.readTrailers()
	r.result.Catalog.Contributors = contributors(r.result.Catalog.Shows)
	r.readCreditsIndex()
	r.readCompanions()
	r.claimPages()
	if err := r.problems.Err(); err != nil {
		return nil, err
	}
	// Every heir of a license reports the same problem with it.
	slices.Sort(r.result.Warnings)
	r.result.Warnings = slices.Compact(r.result.Warnings)
	return r.result, nil
}

type resolver struct {
	src      *Source
	preview  bool
	problems Problems
	result   *Result

	people   map[string]*personFields
	licenses map[string]*licenseFields
	shared   map[string]*Asset

	showPages  map[string]map[string]string // page path to language to show ID
	showFields map[string]*showFields
	showOwners map[string]string // name of the primary page, for diagnostics
	unreadable map[string]bool   // shows whose metadata could not be decoded
}

// readSite decodes settings and site data.
func (r *resolver) readSite() {
	settings := &r.result.Settings
	if err := decode(r.src.Settings, settings); err != nil {
		r.problems.Add(settingsOwner, settingsField, "%v", err)
	}
	if settings.Media.Root == "" {
		settings.Media.Root = "media"
	}
	r.result.Catalog.MediaRoot = settings.Media.Root
	if settings.Media.Mode == "" {
		settings.Media.Mode = "local"
	}
	for _, l := range r.src.Languages {
		if l.BaseURL != r.src.BaseURL {
			r.problems.Add(settingsOwner, "languages."+l.Key+".baseURL", "a separate base URL per language is not supported")
		}
		if l.Digest != r.src.Digest {
			r.problems.Add(settingsOwner, "languages."+l.Key+"."+settingsField, "podcast settings cannot differ between languages")
		}
	}
	readData(r, r.src.Data.People, r.people, personOwner)
	readData(r, r.src.Data.Licenses, r.licenses, licenseOwner)
	readData(r, r.src.Data.Assets, r.shared, sharedAssetOwner)
	for id, p := range r.people {
		if IsBlank(p.Name) {
			r.problems.Add(fmt.Sprintf(personOwner, id), "name", "is required")
		}
		p.Names = r.localizedNames(fmt.Sprintf(personOwner, id), p.Names)
		r.checkLinks(fmt.Sprintf(personOwner, id), "social", p.Social)
		r.checkURL(fmt.Sprintf(personOwner, id), "url", p.URL)
	}
	for id, l := range r.licenses {
		if IsBlank(l.Name) {
			r.problems.Add(fmt.Sprintf(licenseOwner, id), "name", "is required")
		}
		r.checkURL(fmt.Sprintf(licenseOwner, id), "url", l.URL)
		r.checkIdentifier(fmt.Sprintf(licenseOwner, id), l)
	}
}

func readData[T any](r *resolver, raw map[string]json.RawMessage, into map[string]*T, owner string) {
	for id, value := range raw {
		name := fmt.Sprintf(owner, id)
		if !idPattern.MatchString(id) {
			r.problems.Add(name, "", "%s", idRule)
		}
		v := new(T)
		if err := decode(value, v); err != nil {
			r.problems.Add(name, "", "%v", err)
			continue
		}
		into[id] = v
	}
}

const idRule = "an ID may contain only lower-case ASCII letters, digits and single '.', '_' or '-' between them"

// translations are the pages of one logical show or episode.
type translations struct {
	id      string
	primary *SourcePage // the page that carries the podcast metadata
	pages   []*SourcePage
}

func (t *translations) output() map[string]Page {
	pages := make(map[string]Page, len(t.pages))
	for _, p := range t.pages {
		pages[p.Language] = Page{Path: p.Path, URL: p.url(), Title: p.Title}
	}
	return pages
}

// group collects translations by ID. It checks that every page is identified,
// that no language has two pages for the same ID, that Hugo links the pages as
// translations, and that only one of them carries metadata besides the ID.
func (r *resolver) group(pages []*SourcePage, noun string) []*translations {
	groups := map[string]*translations{}
	for _, p := range pages {
		id, ok := r.pageID(p)
		if !ok {
			continue
		}
		g := groups[id]
		if g == nil {
			g = &translations{id: id}
			groups[id] = g
		}
		for _, other := range g.pages {
			if other.Language == p.Language {
				r.problems.Add(p.name(), "podcast.id", "duplicate %s ID %q; it is already used by %s", noun, id, other.name())
			} else if other.TranslationKey != p.TranslationKey {
				r.problems.Add(p.name(), "podcast.id", "%s ID %q is also used by %s, but Hugo does not treat these pages as translations; use the same path or translationKey, or choose another ID", noun, id, other.name())
			}
		}
		g.pages = append(g.pages, p)
	}

	byKey := map[string]*translations{}
	sorted := make([]*translations, 0, len(groups))
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		g := groups[id]
		sorted = append(sorted, g)
		slices.SortStableFunc(g.pages, func(a, b *SourcePage) int {
			return r.languageIndex(a.Language) - r.languageIndex(b.Language)
		})
		for _, p := range g.pages {
			if other, ok := byKey[p.TranslationKey]; ok && other != g {
				r.problems.Add(p.name(), "podcast.id", "this page is a translation of %s, which has the different %s ID %q", other.pages[0].name(), noun, other.id)
			}
			byKey[p.TranslationKey] = g
			if !hasMetadata(p) {
				continue
			}
			if g.primary != nil {
				r.problems.Add(p.name(), "podcast", "only one translation may carry podcast metadata, and %s already does; keep only podcast.id here", g.primary.name())
				continue
			}
			g.primary = p
		}
		if g.primary == nil {
			g.primary = g.pages[0]
			// An ID is all a show needs, but in another language it is more
			// likely that the page with the metadata is not published.
			i := slices.IndexFunc(g.pages, func(p *SourcePage) bool { return r.isDefaultLanguage(p.Language) })
			if i >= 0 && g.pages[i].Type == ShowPageType {
				g.primary = g.pages[i]
				continue
			}
			r.problems.Add(g.primary.name(), "podcast", "has only an ID; if this is a translation, the page with the podcast metadata is missing from this build (is it a draft, scheduled or expired?), otherwise add the metadata here")
		}
	}
	return sorted
}

func (r *resolver) pageID(p *SourcePage) (string, bool) {
	var fields map[string]json.RawMessage
	var id string
	if err := decode(p.Podcast, &fields); err != nil {
		r.problems.Add(p.name(), "podcast", "%v", err)
		return "", false
	}
	if err := decode(fields["id"], &id); err != nil {
		r.problems.Add(p.name(), "podcast.id", "must be a string (quote the value)")
		return "", false
	}
	switch {
	case id == "":
		r.problems.Add(p.name(), "podcast.id", "is required")
	case !idPattern.MatchString(id):
		r.problems.Add(p.name(), "podcast.id", "%s", idRule)
	default:
		return id, true
	}
	return "", false
}

func hasMetadata(p *SourcePage) bool {
	var fields map[string]json.RawMessage
	_ = decode(p.Podcast, &fields) // already checked by pageID
	delete(fields, "id")
	return len(fields) > 0
}

func (r *resolver) languageIndex(key string) int {
	return slices.IndexFunc(r.src.Languages, func(l Language) bool { return l.Key == key })
}

func (r *resolver) isDefaultLanguage(key string) bool {
	i := r.languageIndex(key)
	return i >= 0 && r.src.Languages[i].Default
}

func (r *resolver) defaultLanguage() string {
	for _, l := range r.src.Languages {
		if l.Default {
			return l.Key
		}
	}
	return ""
}

func (r *resolver) readShows() {
	r.showPages = map[string]map[string]string{}
	r.showFields = map[string]*showFields{}
	r.showOwners = map[string]string{}
	r.unreadable = map[string]bool{}
	var pages []*SourcePage
	for i := range r.src.Pages {
		p := &r.src.Pages[i]
		if p.isOwn() && IsBlank(p.Title) {
			r.problems.Add(p.name(), "title", "is required")
		}
		if p.isPodcast() {
			r.checkText(p.name(), "title", p.Title)
		}
		switch {
		case p.isOwn() && p.url() == "":
			r.problems.Add(p.name(), "", "a podcast page needs an HTML output; check its build and outputs settings")
		case p.Type == ShowPageType && p.Kind != "section":
			r.problems.Add(p.name(), "type", "a show must be a section below the home page: put it in <directory>/_index.md")
		case p.Type == EpisodePageType && p.Kind != "page":
			r.problems.Add(p.name(), "type", "an episode must be a regular page, not a section")
		case p.Type == ShowPageType:
			pages = append(pages, p)
		case !p.isPodcast() && len(p.Podcast) > 0 && string(p.Podcast) != "null":
			r.problems.Add(p.name(), "type", "podcast metadata needs type %q or %q", ShowPageType, EpisodePageType)
		}
	}
	if len(pages) > 0 {
		if err := media.CheckSiteBase(r.src.BaseURL); err != nil {
			r.problems.Add(settingsOwner, "baseURL", "%v", err)
		}
	}
	guids := map[string]string{}
	for _, g := range r.group(pages, "show") {
		for _, p := range g.pages {
			if r.showPages[p.Path] == nil {
				r.showPages[p.Path] = map[string]string{}
			}
			r.showPages[p.Path][p.Language] = g.id
			r.result.Catalog.Pages[p.key()] = PageRef{Show: g.id, Digest: p.Digest, TextDigest: p.TextDigest}
		}
		f := &showFields{}
		if err := decode(g.primary.Podcast, f); err != nil {
			r.problems.Add(g.primary.name(), "podcast", "%v", err)
			f = &showFields{} // half of the fields would cause false reports
			r.unreadable[g.id] = true
		}
		r.showFields[g.id], r.showOwners[g.id] = f, g.primary.name()
		r.addShow(g, f)
		if f.GUID == "" {
			continue
		}
		if !uuid5Pattern.MatchString(f.GUID) {
			r.problems.Add(g.primary.name(), "podcast.guid", "must be a UUID of version 5, as in 01234567-89ab-5cde-8f01-23456789abcd; use the one that the podcast already has, or omit the field")
		}
		key := strings.ToLower(f.GUID) // letter case makes no difference in a UUID
		if other, ok := guids[key]; ok {
			r.problems.Add(g.primary.name(), "podcast.guid", "is already used by show %q", other)
		}
		guids[key] = g.id
	}
}

func (r *resolver) addShow(g *translations, f *showFields) {
	owner, user := g.primary.name(), "show/"+g.id
	s := Show{
		ID:              g.id,
		GUID:            f.GUID,
		PrimaryLanguage: g.primary.Language,
		Pages:           g.output(),
		FeedLanguage:    f.FeedLanguage,
		Author:          f.Author,
		Owner:           f.Owner,
		Copyright:       f.Copyright,
		Explicit:        f.Explicit,
		ShowType:        r.choice(owner, "podcast.showType", f.ShowType, "episodic", "serial"),
		Categories:      f.Categories,
		Artwork:         r.asset(owner, "podcast.artwork", user, "artwork", media.Image, "", f.Artwork),
		Banner:          r.asset(owner, "podcast.banner", user, "banner", media.Image, "", f.Banner),
		Credits:         r.credits(owner, f.Credits),
		License:         r.license(licenseText{f.License, g.primary.Language, owner}),
		Platforms:       f.Platforms,
		Social:          f.Social,
		Fediverse:       r.fediverse(owner, f.Fediverse),
		InlineChapters:  r.choice(owner, "podcast.inlineChapters", f.InlineChapters, "off", "manual", "auto"),
		Medium:          f.Medium,
		Locked:          r.locked(owner, f.Locked),
		UpdateFrequency: f.UpdateFrequency,
		Txt:             r.txt(owner, f.Txt),
		Funding:         r.funding(owner, f.Funding),
		Episodes:        []Episode{},
	}
	if s.FeedLanguage == "" {
		if i := r.languageIndex(g.primary.Language); i >= 0 {
			s.FeedLanguage = r.src.Languages[i].Locale
		}
	}
	r.checkLanguages(owner, "podcast.feedLanguage", s.FeedLanguage)
	s.SpokenLanguages = f.SpokenLanguages
	if len(s.SpokenLanguages) == 0 {
		s.SpokenLanguages = []string{s.FeedLanguage}
	}
	r.checkLanguages(owner, "podcast.spokenLanguages", s.SpokenLanguages...)
	r.checkLinks(owner, "podcast.platforms", f.Platforms)
	r.checkLinks(owner, "podcast.social", f.Social)
	r.checkText(owner, "podcast.author", s.Author)
	r.checkText(owner, "podcast.copyright", s.Copyright)
	if s.Owner != nil {
		if s.Owner.Name == "" {
			r.problems.Add(owner, "podcast.owner.name", "is required")
		}
		r.checkText(owner, "podcast.owner.name", s.Owner.Name)
		r.checkText(owner, "podcast.owner.email", s.Owner.Email)
	}
	for _, c := range s.Categories {
		if c.Name == "" || slices.Contains(c.Subcategories, "") {
			r.problems.Add(owner, "podcast.categories", "a category or subcategory has no name")
		}
		for _, name := range append([]string{c.Name}, c.Subcategories...) {
			r.checkText(owner, "podcast.categories", name)
		}
	}
	if f.Medium != "" && !slices.Contains(mediums, f.Medium) {
		r.problems.Add(owner, "podcast.medium", "is not a medium that this module supports; use one of: %s", strings.Join(mediums, ", "))
	}
	r.optionalText(owner, "podcast.updateFrequency", f.UpdateFrequency)
	r.checkSeasons(owner, f.Seasons)
	s.Feed = r.feed(g, f.FeedPath)
	s.Feed.Hubs = r.hubs(owner, f.Hubs)
	r.result.Catalog.Shows = append(r.result.Catalog.Shows, s)
}

// feed reserves the feed address. A path is relative to the primary show page,
// or to the site root if it starts with a slash.
func (r *resolver) feed(g *translations, feedPath string) Feed {
	owner := g.primary.name()
	if feedPath == "" {
		feedPath = defaultFeedPath
	}
	raw, fromRoot := strings.CutPrefix(feedPath, "/")
	if err := media.CheckPath(raw); err != nil {
		r.problems.Add(owner, "podcast.feedPath", "%v", err)
		return Feed{}
	}
	if !fromRoot {
		page, _ := routes.Relative(r.src.BaseURL, g.primary.url())
		raw = path.Join(path.Dir(routes.OutputFile(page)), raw)
	}
	r.result.Claims = append(r.result.Claims, routes.Claim{
		Path: raw, Owner: fmt.Sprintf("the feed of show %q", g.id), Podcast: true,
	})
	return Feed{Path: raw, URL: media.PublicURL(r.src.BaseURL, raw)}
}

// hubs drops repetitions, also those written in another way, and keeps the order.
func (r *resolver) hubs(owner string, addresses []string) []string {
	var out []string
	seen := map[string]bool{}
	for i, address := range addresses {
		field := fmt.Sprintf("podcast.hubs[%d]", i)
		if address == "" {
			r.problems.Add(owner, field, "is empty")
			continue
		}
		if err := media.CheckLink(address); err != nil {
			r.problems.Add(owner, field, "%v", err)
			continue
		}
		key, err := media.SameURLKey(address)
		if err != nil {
			r.problems.Add(owner, field, "%v", err)
			continue
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, address)
		}
	}
	return out
}

func (r *resolver) readEpisodes() {
	var pages []*SourcePage
	translated := map[string][]*SourcePage{}
	for i := range r.src.Pages {
		p := &r.src.Pages[i]
		if p.Type == EpisodePageType && p.Kind == "page" && p.url() != "" {
			pages = append(pages, p)
			translated[p.TranslationKey] = append(translated[p.TranslationKey], p)
		}
	}
	byShow := map[string][]*SourcePage{}
	for _, p := range pages {
		switch shows := r.owningShows(p, translated[p.TranslationKey]); len(shows) {
		case 0:
			r.problems.Add(p.name(), "", "an episode must be below a section with type %q", ShowPageType)
		case 1:
			byShow[shows[0]] = append(byShow[shows[0]], p)
		default:
			r.problems.Add(p.name(), "", "it is not clear which show this episode belongs to: %q; translate the _index.md of its show into the language %q", shows, p.Language)
		}
	}
	for i := range r.result.Catalog.Shows {
		show := &r.result.Catalog.Shows[i]
		guids := map[string]string{}
		for _, g := range r.group(byShow[show.ID], "episode") {
			for _, p := range g.pages {
				r.result.Catalog.Pages[p.key()] = PageRef{Show: show.ID, Episode: g.id, Digest: p.Digest, TextDigest: p.TextDigest}
			}
			e := r.episode(show, g)
			show.Episodes = append(show.Episodes, e)
			if e.GUID == nil {
				continue
			}
			if other, ok := guids[e.GUID.Value]; ok {
				r.problems.Add(g.primary.name(), "podcast.guid", "is already used by episode %q of the same show", other)
			}
			guids[e.GUID.Value] = g.id
		}
		slices.SortFunc(show.Episodes, func(a, b Episode) int {
			if c := b.PublishedAt.Compare(a.PublishedAt); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
}

// owningShows returns the show an episode belongs to, or all candidates if that
// is ambiguous. The nearest show section above the page in its own language is
// the owner. A translated episode does not need a translated show, so sections
// of other languages count too if they are nearer. If several shows remain, the
// owner of a translation of the same episode decides.
func (r *resolver) owningShows(p *SourcePage, translated []*SourcePage) []string {
	var candidates []string
	for dir := range parents(p.Path) {
		languages := r.showPages[dir]
		if own, ok := languages[p.Language]; ok {
			candidates = append(candidates, own)
			break
		}
		if len(candidates) == 0 { // only the nearest section of other languages
			candidates = slices.Collect(maps.Values(languages))
		}
	}
	candidates = distinct(candidates)
	if len(candidates) < 2 {
		return candidates
	}
	var owners []string
	for _, t := range translated {
		for dir := range parents(t.Path) {
			if own, ok := r.showPages[dir][t.Language]; ok {
				if t != p && slices.Contains(candidates, own) {
					owners = append(owners, own)
				}
				break
			}
		}
	}
	if owners = distinct(owners); len(owners) == 1 {
		return owners
	}
	return candidates
}

func distinct(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}

// parents yields the paths above a page path, nearest first.
func parents(pagePath string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for dir := path.Dir(pagePath); yield(dir) && dir != "/" && dir != "."; {
			dir = path.Dir(dir)
		}
	}
}

func (r *resolver) episode(show *Show, g *translations) Episode {
	owner := g.primary.name()
	user := "episode/" + show.ID + "/" + g.id
	f := &episodeFields{}
	if err := decode(g.primary.Podcast, f); err != nil {
		r.problems.Add(owner, "podcast", "%v", err)
		return Episode{ID: g.id}
	}
	inherited := r.showFields[show.ID]
	e := Episode{
		ID:                g.id,
		GUID:              f.GUID,
		PrimaryLanguage:   g.primary.Language,
		Pages:             g.output(),
		PublishedAt:       g.primary.PublishDate,
		EpisodeType:       r.choice(owner, "podcast.episodeType", f.EpisodeType, "full", "bonus", "trailer"),
		Season:            f.Season,
		Episode:           f.Episode,
		EpisodeDisplay:    f.EpisodeDisplay,
		Duration:          f.Duration,
		Explicit:          f.Explicit,
		EffectiveExplicit: f.Explicit,
		SpokenLanguages:   f.SpokenLanguages,
		Audio:             r.asset(owner, "podcast.audio", user, "audio", media.Audio, "", f.Audio),
		Artwork:           r.asset(owner, "podcast.artwork", user, "artwork", media.Image, "", f.Artwork),
		Banner:            r.asset(owner, "podcast.banner", user, "banner", media.Image, "", f.Banner),
		Chapters:          r.asset(owner, "podcast.chapters", user, "chapters", media.Chapters, "", f.Chapters),
		InlineChapters:    f.InlineChapters,
		Credits:           r.credits(owner, f.Credits),
		License:           r.license(licenseText{f.License, g.primary.Language, owner}, licenseText{inherited.License, show.PrimaryLanguage, r.showOwners[show.ID]}),
		Platforms:         f.Platforms,
		Discussion:        f.Discussion,
		Txt:               r.txt(owner, f.Txt),
		Funding:           r.funding(owner, f.Funding),
	}
	if e.Season != nil {
		if i := slices.IndexFunc(inherited.Seasons, func(s seasonField) bool {
			return s.Number != nil && *s.Number == *e.Season
		}); i >= 0 {
			e.SeasonName = inherited.Seasons[i].Name
		}
	}
	r.optionalText(owner, "podcast.episodeDisplay", e.EpisodeDisplay)
	if e.EpisodeDisplay != "" && e.Episode == nil {
		r.problems.Add(owner, "podcast.episodeDisplay", "is shown instead of a number, so it needs podcast.episode")
	}
	if e.EffectiveExplicit == nil {
		e.EffectiveExplicit = show.Explicit
	}
	if e.Artwork == "" {
		e.Artwork = show.Artwork
	}
	if e.InlineChapters == "" {
		e.InlineChapters = show.InlineChapters
	}
	r.choice(owner, "podcast.inlineChapters", e.InlineChapters, "off", "manual", "auto")
	if len(e.SpokenLanguages) == 0 {
		e.SpokenLanguages = show.SpokenLanguages
	}
	r.checkLanguages(owner, "podcast.spokenLanguages", e.SpokenLanguages...)

	if e.PublishedAt.Year() <= 1 {
		r.problems.Add(owner, "date", "is required and should include a UTC offset")
	}
	if f.Audio == nil {
		r.problems.Add(owner, "podcast.audio", "is required")
	}
	if e.GUID == nil || e.GUID.Value == "" {
		e.GUID = nil
		if r.preview {
			// The address of a preview must not be suggested as an identifier.
			r.result.Warnings.Add(owner, "podcast.guid", "is required before publication")
		} else {
			r.problems.Add(owner, "podcast.guid", "is required and must never change after publication; to use the current address, add: guid: %q", g.primary.url())
		}
	} else {
		r.checkText(owner, "podcast.guid", e.GUID.Value)
		if p := e.GUID.IsPermaLink; p != nil && *p && !e.GUID.IsWebURL() {
			r.problems.Add(owner, "podcast.guid", "isPermaLink is true, but the value is not an http or https address with a host name; set isPermaLink to false and keep the value")
		}
	}
	for field, n := range map[string]*int{"season": e.Season, "episode": e.Episode} {
		if n != nil && *n < 0 {
			r.problems.Add(owner, "podcast."+field, "cannot be negative; omit the field if it does not apply")
		}
	}
	if e.Duration != nil && *e.Duration < 1 {
		r.problems.Add(owner, "podcast.duration", "must be greater than zero; omit the field if it does not apply")
	}
	e.Transcripts = r.transcripts(owner, user, f.Transcripts, e.SpokenLanguages[0])
	r.checkLinks(owner, "podcast.platforms", f.Platforms)
	if d := f.Discussion; d != nil {
		if d.RootURI != "" {
			if err := media.CheckURI(d.RootURI); err != nil {
				r.problems.Add(owner, "podcast.discussion.rootURI", "%v", err)
			}
		}
		r.checkURL(owner, "podcast.discussion.url", d.URL)
		r.checkDiscussionProtocol(owner, d)
	}
	return e
}

func (r *resolver) transcripts(owner, user string, fields []transcriptField, language string) []Transcript {
	var out []Transcript
	seen := map[string]bool{}
	for i, f := range fields {
		field := fmt.Sprintf("podcast.transcripts[%d]", i)
		t := Transcript{Language: f.Language, Format: strings.ToLower(f.Format), Rel: f.Rel}
		if t.Language == "" {
			t.Language = language
		}
		r.checkLanguages(owner, field+".language", t.Language)
		if t.Format == "" {
			source := f.Source
			if shared := r.shared[f.Ref]; shared != nil {
				source = shared.Source
			}
			t.Format = media.Extension(source)
		}
		switch {
		case t.Rel == "":
		case t.Rel != captions:
			r.problems.Add(owner, field+".rel", "only %q is supported; omit the field for any other transcript", captions)
		case t.Format == "html":
			r.problems.Add(owner, field+".rel", "%q needs a timed format: srt, vtt or json; remove the field", captions)
		}
		name := "transcript/" + t.Language + "." + t.Format
		// Language tags that differ in letter case only mean the same.
		pair := strings.ToLower(name)
		if seen[pair] {
			r.problems.Add(owner, field, "there is already a transcript with language %q and format %q", t.Language, t.Format)
			continue
		}
		seen[pair] = true
		t.Asset = r.asset(owner, field, user, name, media.Transcript, t.Format, &AssetField{Ref: f.Ref, Asset: f.Asset})
		out = append(out, t)
	}
	return out
}

// asset records the use of an asset and returns its stable reference. Inline
// assets are named after their user, never after a path or a slug.
func (r *resolver) asset(owner, field, user, role string, kind media.Kind, format string, a *AssetField) string {
	if a == nil {
		return ""
	}
	use := AssetUse{
		Ref: user + "/" + role, Kind: kind, Format: format, Asset: a.Asset,
		UsedBy: user + "/" + role, Owner: owner, Field: field,
	}
	if a.Ref != "" {
		shared, ok := r.shared[a.Ref]
		switch {
		case !idPattern.MatchString(a.Ref): // perhaps an address, so do not repeat it
			r.problems.Add(owner, field+".ref", "is not the ID of an asset in data/podcasts/assets; %s", idRule)
			return ""
		case !ok:
			r.problems.Add(owner, field+".ref", "there is no asset %q in data/podcasts/assets", a.Ref)
			return ""
		case a.Asset != Asset{}:
			r.problems.Add(owner, field, "use either ref or an inline asset, not both")
			return ""
		}
		use.Ref, use.Asset = "shared/"+a.Ref, *shared
		use.Owner, use.Field = fmt.Sprintf(sharedAssetOwner, a.Ref), ""
	}
	r.result.Assets = append(r.result.Assets, use)
	return use.Ref
}

// credits expands groups of roles into distinct credits, in the written order.
func (r *resolver) credits(owner string, fields []creditField) []Credit {
	var out []Credit
	for i, f := range fields {
		field := fmt.Sprintf("podcast.credits[%d]", i)
		person, ok := r.people[f.Person]
		switch {
		case f.Person == "":
			r.problems.Add(owner, field+".person", "is required")
			continue
		case !ok:
			if _, invalid := r.src.Data.People[f.Person]; !invalid {
				r.problems.Add(owner, field+".person", "there is no person %q in data/podcasts/people", f.Person)
			}
			continue
		case len(f.Roles) == 0 || slices.ContainsFunc(f.Roles, IsBlank):
			r.problems.Add(owner, field+".roles", "needs at least one role and no empty ones")
		}
		if f.Group != "" && IsBlank(f.Group) {
			r.problems.Add(owner, field+".group", "is blank; omit the field if there is no group")
		}
		r.checkText(owner, field+".group", f.Group)
		for _, role := range f.Roles {
			r.checkText(owner, field+".roles", role)
		}
		r.addPerson(f.Person, person)
		for _, role := range f.Roles {
			if c := (Credit{Person: f.Person, Group: f.Group, Role: role}); !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

func (r *resolver) addPerson(id string, f *personFields) {
	if _, ok := r.result.Catalog.People[id]; ok {
		return
	}
	owner := fmt.Sprintf(personOwner, id)
	r.checkText(owner, "name", f.Name)
	for language, name := range f.Names {
		r.checkText(owner, "names."+language, name)
	}
	r.result.Catalog.People[id] = Person{
		Name: f.Name, Names: f.Names, URL: f.URL, Social: f.Social,
		Avatar: r.asset(owner, "avatar", "person/"+id, "avatar", media.Image, "", f.Avatar),
	}
}

// localizedNames returns the names by language key in lower case, as Hugo has
// them. A blank name counts as absent, so that the default name is shown.
func (r *resolver) localizedNames(owner string, names map[string]string) map[string]string {
	out := make(map[string]string, len(names))
	written := make(map[string]string, len(names))
	for _, language := range slices.Sorted(maps.Keys(names)) {
		key := strings.ToLower(language)
		if first, ok := written[key]; ok {
			r.problems.Add(owner, "names", "the language keys %q and %q mean the same language; keep one of them", first, language)
			continue
		}
		written[key] = language
		if name := names[language]; !IsBlank(name) {
			out[key] = name
		}
	}
	return out
}

// licenseText is a license choice, the language it is written in and the page
// that states it.
type licenseText struct {
	*LicenseChoice
	language string
	owner    string
}

// license returns the first stated choice, or that of the site. A choice
// replaces an inherited one completely.
func (r *resolver) license(choices ...licenseText) *License {
	field := "podcast.license"
	i := slices.IndexFunc(choices, func(c licenseText) bool { return c.LicenseChoice != nil })
	if i < 0 {
		if r.result.Settings.License == nil {
			return nil
		}
		i = 0
		choices = []licenseText{{r.result.Settings.License, r.defaultLanguage(), settingsOwner}}
		field = settingsField + ".license"
	}
	choice := choices[i]
	owner := choice.owner
	if choice.OptOut {
		if *choice.LicenseChoice != (LicenseChoice{OptOut: true}) {
			r.problems.Add(owner, field, "optOut cannot be combined with other fields")
		}
		return nil
	}
	l, ok := r.licenses[choice.ID]
	switch {
	case choice.ID == "":
		r.problems.Add(owner, field+".id", "is required, unless optOut is true")
		return nil
	case !ok:
		if _, invalid := r.src.Data.Licenses[choice.ID]; !invalid {
			r.problems.Add(owner, field+".id", "there is no license %q in data/podcasts/licenses", choice.ID)
		}
		return nil
	}
	return &License{
		ID: choice.ID, Name: l.Name, URL: l.URL,
		Attribution: choice.Attribution, Exceptions: choice.Exceptions, Language: choice.language,
		Declaration: r.declaration(owner, field, choice.LicenseChoice, l),
	}
}

// choice returns value, or the first option if value is empty.
func (r *resolver) choice(owner, field, value string, options ...string) string {
	if value == "" {
		return options[0]
	}
	if !slices.Contains(options, value) {
		r.problems.Add(owner, field, "unknown value %q; use one of: %s", value, strings.Join(options, ", "))
	}
	return value
}

func (r *resolver) checkLanguages(owner, field string, tags ...string) {
	for _, tag := range tags {
		if !languagePattern.MatchString(tag) {
			r.problems.Add(owner, field, "%q is not a language tag such as \"en\" or \"en-GB\"", tag)
		}
	}
}

func (r *resolver) checkLinks(owner, field string, links []Link) {
	for i, l := range links {
		at := fmt.Sprintf("%s[%d]", field, i)
		if IsBlank(l.Name) {
			r.problems.Add(owner, at+".name", "is required")
		}
		if l.URL == "" {
			r.problems.Add(owner, at+".url", "is required")
		}
		r.checkURL(owner, at+".url", l.URL)
	}
}

func (r *resolver) checkText(owner, field, value string) {
	if err := CheckText(value); err != nil {
		r.problems.Add(owner, field, "%v", err)
	}
}

// requiredText and optionalText are for texts that feeds publish as written.
func (r *resolver) requiredText(owner, field, value string) {
	if IsBlank(value) {
		r.problems.Add(owner, field, "is required")
	}
	r.checkText(owner, field, value)
}

func (r *resolver) optionalText(owner, field, value string) {
	if value != "" && IsBlank(value) {
		r.problems.Add(owner, field, "is blank; omit the field instead")
	}
	r.checkText(owner, field, value)
}

// checkSecureURL is for a required address in an element of the podcast namespace.
func (r *resolver) checkSecureURL(owner, field, value string) {
	if value == "" {
		r.problems.Add(owner, field, "is required")
	} else if err := media.CheckLink(value); err != nil {
		r.problems.Add(owner, field, "%v", err)
	} else if !media.IsHTTPS(value) {
		r.problems.Add(owner, field, "must use https, which the podcast namespace requires")
	}
}

func listField(list string, i int) string { return fmt.Sprintf("%s[%d]", list, i) }

func (r *resolver) checkURL(owner, field, value string) {
	if value == "" {
		return
	}
	if err := media.CheckLink(value); err != nil {
		r.problems.Add(owner, field, "%v", err)
	}
}

// claimPages claims the outputs and aliases of every page. Only the rendered
// site shows where Hugo puts bundled files, so they are checked there.
func (r *resolver) claimPages() {
	for i := range r.src.Pages {
		p := &r.src.Pages[i]
		claim := func(file, owner string) {
			r.result.Claims = append(r.result.Claims, routes.Claim{Path: file, Owner: owner, Podcast: p.isOwn()})
		}
		for _, o := range p.Outputs {
			if o.Format == catalogFormat {
				continue // exists only while the catalog is generated
			}
			if rel, ok := routes.Relative(r.src.BaseURL, o.URL); ok {
				claim(routes.OutputFile(rel), p.name())
			}
		}
		if len(p.Outputs) == 0 {
			continue // Hugo writes neither the page nor its aliases
		}
		for _, alias := range p.Aliases {
			if rel, ok := routes.RelativePath(r.src.BaseURL, alias); ok {
				claim(routes.AliasFile(rel), "an alias of "+p.name())
			}
		}
		for _, res := range p.Resources {
			if (p.isPodcast() || p.isCompanion()) && (res.Type == "audio" || res.Type == "video") {
				r.problems.Add(p.name(), "", "bundled file %q would be published by Hugo as is; move it to the media root and refer to it from podcast metadata", res.Name)
			}
		}
	}
}
