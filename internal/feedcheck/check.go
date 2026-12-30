// Package feedcheck compares a published podcast feed with the catalog and the
// media inventory. It is independent of the writer of the feeds: it uses nothing
// of internal/feed, so that a mistake there cannot pass as correct. The only
// rules that it shares with the writer are those of internal/content and
// internal/media.
// Its reports name shows, episodes and fields, but never a value from the feed
// or an address, because either may be private.
package feedcheck

import (
	"fmt"
	"strconv"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// limit is the number of problems that are listed for one feed.
const limit = 10

// Checker knows what the feeds must say.
type Checker struct {
	preview bool
	assets  map[string]inventory.Asset
}

// New returns a checker for the feeds of one build.
func New(catalog *content.Catalog, inv *inventory.Inventory) *Checker {
	c := &Checker{preview: catalog.Profile == "preview", assets: map[string]inventory.Asset{}}
	for _, a := range inv.Assets {
		c.assets[a.Ref] = a
	}
	return c
}

// Check returns what is wrong with the published feed of a show.
func (c *Checker) Check(show *content.Show, feed []byte) content.Problems {
	f := &findings{seen: map[string]bool{}}
	owner := fmt.Sprintf("show %q", show.ID)
	switch root, line := parse(feed); {
	case root == nil:
		f.add(owner, "", "its feed is not well-formed XML, at line %d", line)
	case root.name != "rss":
		f.add(owner, "", "has an element that a feed of this module cannot have here, at line %d", root.line)
	default:
		f.shape(root, rssRule, owner, "rss")
		switch version := root.attr("version"); {
		case version == nil:
			f.add(owner, "rss.version", "is missing")
		case *version != "2.0":
			f.add(owner, "rss.version", "is not 2.0")
		}
		if channel := root.first("channel"); channel == nil {
			f.add(owner, "channel", "is missing")
		} else {
			c.channel(f, show, owner, channel)
			c.items(f, show, owner, channel.all("item"))
		}
	}
	if more := len(f.list) - limit; more > 0 {
		rest := "more problems that are not listed"
		if more == 1 {
			rest = "more problem that is not listed"
		}
		f.list = f.list[:limit]
		// content.Problems sorts its lines, so this one cannot refer to a place.
		f.list.Add(owner, "", "its feed has %d %s", more, rest)
	}
	return f.list
}

// findings are the problems of one feed, each once and in the order of the checks.
type findings struct {
	list content.Problems
	seen map[string]bool
}

func (f *findings) add(owner, field, format string, args ...any) {
	n := len(f.list)
	f.list.Add(owner, field, format, args...)
	if f.seen[f.list[n]] {
		f.list = f.list[:n]
		return
	}
	f.seen[f.list[n]] = true
}

// expect compares a value of the feed with the one that the source requires.
// A nil means that there is none.
func (f *findings) expect(owner, field string, got, want *string, source string) {
	switch {
	case want == nil:
		if got != nil {
			f.add(owner, field, "is not expected")
		}
	case got == nil:
		f.add(owner, field, "is missing")
	case *got != *want:
		f.add(owner, field, "differs from the %s", source)
	}
}

// both reports an element that is missing or not expected, and returns whether
// there is something to compare inside.
func (f *findings) both(owner, field string, e *element, want bool) bool {
	switch {
	case want && e == nil:
		f.add(owner, field, "is missing")
	case !want && e != nil:
		f.add(owner, field, "is not expected")
	}
	return want && e != nil
}

// inOrder pairs the elements of an ordered list with the n that must be there.
func (f *findings) inOrder(owner, path string, got []*element, n int, compare func(i int, e *element, field string)) {
	for i := range max(n, len(got)) {
		field := fmt.Sprintf("%s[%d]", path, i+1)
		switch {
		case i >= len(got):
			f.add(owner, field, "is missing")
		case i >= n:
			f.add(owner, field, "is not expected")
		default:
			compare(i, got[i], field)
		}
	}
}

// asset looks up a reference of the catalog.
func (c *Checker) asset(f *findings, owner, field, ref string) (inventory.Asset, bool) {
	a, ok := c.assets[ref]
	if !ok {
		f.add(owner, field, "has no asset in the inventory")
	}
	return a, ok
}

// optional is the form of a value that is left out if it is empty.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func number(n *int) *string {
	if n == nil {
		return nil
	}
	return some(strconv.Itoa(*n))
}

// positive is number for the iTunes tags of seasons and episodes, which a feed
// does not have for 0.
func positive(n *int) *string {
	if n != nil && *n == 0 {
		return nil
	}
	return number(n)
}

func boolean(b *bool) *string {
	if b == nil {
		return nil
	}
	return some(strconv.FormatBool(*b))
}

func (c *Checker) channel(f *findings, show *content.Show, owner string, channel *element) {
	page := show.Pages[show.PrimaryLanguage]
	block := ""
	if c.preview {
		block = "Yes"
	}
	for _, v := range []struct {
		name string
		want *string
	}{
		{"title", &page.Title},
		{"link", &page.URL},
		{"language", &show.FeedLanguage},
		{"copyright", optional(show.Copyright)},
		{"itunes:author", optional(show.Author)},
		{"itunes:type", &show.ShowType},
		{"itunes:explicit", boolean(show.Explicit)},
		{"itunes:block", optional(block)},
		{"podcast:guid", optional(show.GUID)},
		{"podcast:medium", optional(show.Medium)},
	} {
		f.expect(owner, "channel."+v.name, channel.first(v.name).value(), v.want, "catalog")
	}
	switch text := channel.first("description").value(); {
	case text == nil:
		f.add(owner, "channel.description", "is missing")
	case blank(*text):
		f.add(owner, "channel.description", "is blank")
	}
	c.links(f, show, owner, channel.all("atom:link"))
	if o, e := show.Owner, channel.first("itunes:owner"); f.both(owner, "channel.itunes:owner", e, o != nil) {
		f.expect(owner, "channel.itunes:owner.itunes:name", e.first("itunes:name").value(), &o.Name, "catalog")
		f.expect(owner, "channel.itunes:owner.itunes:email", e.first("itunes:email").value(), optional(o.Email), "catalog")
	}
	c.artwork(f, show, owner, channel, page)
	categories(f, show, owner, channel)
}

func (c *Checker) links(f *findings, show *content.Show, owner string, links []*element) {
	var hubs []string
	if !c.preview {
		hubs = show.Feed.Hubs
	}
	self, found := false, 0
	for i, e := range links {
		field := fmt.Sprintf("channel.atom:link[%d]", i+1)
		switch rel := e.attr("rel"); {
		case rel == nil:
			f.add(owner, field+".rel", "is missing")
		case *rel == "self" && self:
			f.add(owner, field, "appears more than once")
		case *rel == "self":
			self = true
			f.expect(owner, field+".href", e.attr("href"), &show.Feed.URL, "catalog")
			f.expect(owner, field+".type", e.attr("type"), some("application/rss+xml"), "media type of a feed")
		case *rel == "hub":
			if found >= len(hubs) {
				f.add(owner, field, "is not expected")
			} else {
				f.expect(owner, field+".href", e.attr("href"), &hubs[found], "catalog")
				f.expect(owner, field+".type", e.attr("type"), nil, "catalog")
			}
			found++
		default:
			f.add(owner, field+".rel", "is not expected")
		}
	}
	if !self {
		f.add(owner, "channel.atom:link", "the link of the feed to itself is missing")
	}
	if found < len(hubs) {
		f.add(owner, "channel.atom:link", "a hub is missing")
	}
}

func (c *Checker) artwork(f *findings, show *content.Show, owner string, channel *element, page content.Page) {
	image, itunes := channel.first("image"), channel.first("itunes:image")
	wanted := show.Artwork != ""
	hasImage := f.both(owner, "channel.image", image, wanted)
	hasITunes := f.both(owner, "channel.itunes:image", itunes, wanted)
	if !wanted {
		return
	}
	a, ok := c.asset(f, owner, "channel.itunes:image", show.Artwork)
	if !ok {
		return
	}
	if hasImage {
		f.expect(owner, "channel.image.url", image.first("url").value(), &a.EffectiveURL, "inventory")
		f.expect(owner, "channel.image.title", image.first("title").value(), &page.Title, "catalog")
		f.expect(owner, "channel.image.link", image.first("link").value(), &page.URL, "catalog")
	}
	if hasITunes {
		f.expect(owner, "channel.itunes:image.href", itunes.attr("href"), &a.EffectiveURL, "inventory")
	}
}

// categories compares the nested iTunes categories and the flat list of the same
// names, each once.
func categories(f *findings, show *content.Show, owner string, channel *element) {
	text := func(e *element, field, want string) {
		f.expect(owner, field+".text", e.attr("text"), &want, "catalog")
	}
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, category := range show.Categories {
		add(category.Name)
		for _, name := range category.Subcategories {
			add(name)
		}
	}
	f.inOrder(owner, "channel.itunes:category", channel.all("itunes:category"), len(show.Categories),
		func(i int, e *element, field string) {
			category := show.Categories[i]
			text(e, field, category.Name)
			f.inOrder(owner, field+".itunes:category", e.all("itunes:category"), len(category.Subcategories),
				func(j int, e *element, field string) { text(e, field, category.Subcategories[j]) })
		})
	f.inOrder(owner, "channel.category", channel.all("category"), len(names),
		func(i int, e *element, field string) { f.expect(owner, field, e.value(), &names[i], "catalog") })
}
