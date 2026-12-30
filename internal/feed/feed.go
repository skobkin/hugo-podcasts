// Package feed writes the podcast RSS feed of each show from the catalog, the
// media inventory and the texts that Hugo has rendered. The same input always
// gives the same bytes: nothing depends on the current time or on files.
package feed

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

// MIMEType is the media type of a feed.
const MIMEType = "application/rss+xml"

// pubDate is the date format of RSS 2.0 (RFC 822 with a four-digit year).
const pubDate = "Mon, 02 Jan 2006 15:04:05 -0700"

// These start the placeholders that Hugo replaces after rendering.
const (
	postProcessed = "__h_pp_l1"
	deferred      = "__hdeferred/"
)

// Text is what a feed needs of a page besides the catalog.
type Text struct {
	Owner       string // names the page in diagnostics
	HTML        string // rendered content
	Description string // "description" in front matter, plain text
}

// Input is everything that feeds are made of.
type Input struct {
	Catalog   *content.Catalog
	Inventory *inventory.Inventory
	Texts     map[string]Text // by key of Catalog.Pages
	// Chapters are those of the chapters files, by asset reference.
	Chapters map[string][]tracks.Chapter
	// CanonifyURLs and RelativeURLs are Hugo's settings. With either, an address
	// with a leading slash is relative to the base URL, not to the server root.
	CanonifyURLs, RelativeURLs bool
	// Serving makes local enclosures and images point to the development server,
	// as podcasts/asset.html does, and not to their legacy URLs.
	Serving bool
}

// prologue is how every feed starts.
const prologue = xml.Header + `<rss version="2.0" xmlns:atom="` + atomNamespace + `" xmlns:content="` + contentNamespace + `" xmlns:itunes="` + itunesNamespace + `" xmlns:podcast="` + podcastNamespace + `">
  <channel>
`

// prologues has the earlier ones too, so that an old feed is still recognized
// after an update of this module. They are literal and must not change.
var prologues = []string{
	prologue,
	// Before the podcast namespace was added.
	`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
`,
}

// IsGenerated reports whether r starts like a feed of this package. The exact
// bytes tell it from a podcast feed that a site makes with a template.
func IsGenerated(r io.Reader) (bool, error) {
	var longest int
	for _, p := range prologues {
		longest = max(longest, len(p))
	}
	head := make([]byte, longest)
	n, err := io.ReadFull(r, head)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return slices.ContainsFunc(prologues, func(p string) bool { return strings.HasPrefix(string(head[:n]), p) }), err
}

// Build returns the feed of every show by show ID, or content.Problems as the
// error. The warnings name what a feed leaves out.
func Build(in Input) (feeds map[string][]byte, warnings content.Problems, err error) {
	b := &builder{Input: in, assets: map[string]inventory.Asset{}}
	for _, a := range in.Inventory.Assets {
		b.assets[a.Ref] = a
	}
	feeds = map[string][]byte{}
	for i := range in.Catalog.Shows {
		show := &in.Catalog.Shows[i]
		doc := rss{
			Version: "2.0",
			Atom:    atomNamespace,
			Content: contentNamespace,
			ITunes:  itunesNamespace,
			Podcast: podcastNamespace,
			Channel: b.channel(show),
		}
		var out bytes.Buffer
		out.WriteString(xml.Header)
		e := xml.NewEncoder(&out)
		e.Indent("", "  ")
		if err := e.Encode(doc); err != nil {
			return nil, nil, fmt.Errorf("cannot write the feed of show %q: %w", show.ID, err)
		}
		out.WriteByte('\n')
		feeds[show.ID] = out.Bytes()
	}
	if err := b.problems.Err(); err != nil {
		return nil, nil, err
	}
	slices.Sort(b.warnings)
	return feeds, slices.Compact(b.warnings), nil
}

type builder struct {
	Input
	assets   map[string]inventory.Asset
	problems content.Problems
	warnings content.Problems
}

func (b *builder) preview() bool { return b.Catalog.Profile == "preview" }

func (b *builder) channel(show *content.Show) channel {
	page := show.Pages[show.PrimaryLanguage]
	text := b.text(show.PrimaryLanguage, page)
	c := channel{
		Title:       page.Title,
		Link:        page.URL,
		Description: cdata{cmp.Or(text, html.EscapeString(page.Title))}, // required by RSS
		Language:    show.FeedLanguage,
		Copyright:   show.Copyright,
		AtomLinks:   []atomLink{{Rel: "self", Href: show.Feed.URL, Type: MIMEType}},
		Author:      show.Author,
		Type:        show.ShowType,
		Explicit:    show.Explicit,
	}
	if b.preview() {
		c.Block = "Yes" // no directory should list it, and no hub hears of it
	} else {
		for _, hub := range show.Feed.Hubs {
			c.AtomLinks = append(c.AtomLinks, atomLink{Rel: "hub", Href: hub})
		}
	}
	if o := show.Owner; o != nil {
		c.Owner = &owner{Name: o.Name, Email: o.Email}
	}
	if address := b.url(show.Artwork); address != "" {
		c.Image = &image{URL: address, Title: page.Title, Link: page.URL}
		c.Artwork = &href{address}
	}
	addStandard := func(name string) {
		if !slices.Contains(c.StandardCategories, name) {
			c.StandardCategories = append(c.StandardCategories, name)
		}
	}
	for _, category := range show.Categories {
		out := itunesCategory{Text: category.Name}
		addStandard(category.Name)
		for _, name := range category.Subcategories {
			out.Subcategories = append(out.Subcategories, itunesCategory{Text: name})
			addStandard(name)
		}
		c.Categories = append(c.Categories, out)
	}
	b.describe(show, &c)
	shared := sharedDeclaration(show)
	c.License = declared(shared)

	enclosures := map[string]string{} // address to episode ID
	for i := range show.Episodes {
		e := &show.Episodes[i]
		out := b.item(show, e)
		if shared == nil && e.License != nil {
			out.License = declared(e.License.Declaration)
		}
		c.Items = append(c.Items, out)
		address := b.url(e.Audio)
		key, err := media.SameURLKey(address)
		if err != nil {
			b.problems.Add(owned(show, e), "podcast.audio", "%v", err)
		} else if other, ok := enclosures[key]; ok {
			b.problems.Add(owned(show, e), "podcast.audio", "has the same address as the audio of episode %q; podcast apps would take both for one download, so give each episode its own file", other)
		}
		enclosures[key] = e.ID
	}
	return c
}

func owned(show *content.Show, e *content.Episode) string {
	return fmt.Sprintf("episode %q of show %q", e.ID, show.ID)
}

// nonZero leaves 0 out of the iTunes numbers, for which Apple asks for a non-zero
// integer. The podcast namespace takes 0, so its tags keep it.
func nonZero(n *int) *int {
	if n == nil || *n == 0 {
		return nil
	}
	return n
}

func (b *builder) item(show *content.Show, e *content.Episode) item {
	page := e.Pages[e.PrimaryLanguage]
	audio := b.assets[e.Audio]
	out := item{
		Title:       page.Title,
		Link:        page.URL,
		PubDate:     e.PublishedAt.Format(pubDate),
		Enclosure:   enclosure{URL: b.url(e.Audio), Length: audio.Size, Type: audio.MIMEType},
		EpisodeType: e.EpisodeType,
		Season:      nonZero(e.Season),
		Episode:     nonZero(e.Episode),
		Duration:    e.Duration,
		Explicit:    e.EffectiveExplicit,
	}
	if e.GUID != nil {
		out.GUID = &guid{Value: e.GUID.Value, IsPermaLink: e.GUID.IsPermaLink}
		if e.GUID.IsPermaLink == nil && !e.GUID.IsWebURL() {
			out.GUID.IsPermaLink = new(bool) // an omitted flag would mean true
		}
	}
	text := b.text(e.PrimaryLanguage, page)
	// After the fallback to the description, which the list must not displace.
	if e.InlineChapters == "auto" {
		text = withChapters(text, b.Chapters[e.Chapters])
	}
	if text != "" {
		out.Description, out.Content = &cdata{text}, &cdata{text}
	}
	if e.Artwork != show.Artwork { // otherwise the channel has it
		out.Artwork = &href{b.url(e.Artwork)}
	}
	b.describeItem(show, e, &out)
	return out
}

// text returns the content of a page as HTML that means the same without the
// page around it, or its plain description if it has no content.
func (b *builder) text(language string, page content.Page) string {
	t, ok := b.Texts[language+":"+page.Path]
	if !ok {
		b.problems.Add(content.PageName("", page.Path, language), "", "its text is missing, so the feed cannot be written; run the command again")
		return ""
	}
	if err := content.CheckText(t.HTML); err != nil {
		b.problems.Add(t.Owner, "content", "%v", err)
		return ""
	}
	if strings.Contains(t.HTML, postProcessed) {
		b.problems.Add(t.Owner, "content", "uses resources.PostProcess, whose result does not exist yet when the feed is written; use the resource without it")
		return ""
	}
	if strings.Contains(t.HTML, deferred) {
		b.problems.Add(t.Owner, "content", "uses templates.Defer, whose result does not exist yet when the feed is written; use the template without it")
		return ""
	}
	if err := content.CheckText(t.Description); err != nil {
		b.problems.Add(t.Owner, "description", "%v", err)
		return ""
	}
	resolve, err := newResolver(page.URL, b.Catalog.BaseURL, b.slash())
	if err != nil {
		b.problems.Add(t.Owner, "url", "%v", err)
		return ""
	}
	body, err := standalone(t.HTML, resolve)
	if err == nil {
		err = content.CheckText(body) // a rewritten attribute has no character references
	}
	if err != nil {
		b.problems.Add(t.Owner, "content", "%v", err)
	}
	return cmp.Or(body, html.EscapeString(strings.TrimSpace(t.Description)))
}

// slash follows Hugo, which avoids a repeated path only if it writes the complete
// base URL. RelativeURLs takes precedence and writes "../".
func (b *builder) slash() slashMode {
	switch {
	case b.RelativeURLs:
		return slashIsBase
	case b.CanonifyURLs:
		return slashIsInBase
	}
	return slashIsRoot
}

// url returns the public address of an asset, or "" for an empty reference.
func (b *builder) url(ref string) string {
	a := b.assets[ref]
	if b.Serving && a.Mode == inventory.Local {
		return a.PublicURL
	}
	return a.EffectiveURL
}
