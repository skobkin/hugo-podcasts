package feedcheck

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// pubDate is the date format of RSS 2.0, written here again on purpose.
const pubDate = "Mon, 02 Jan 2006 15:04:05 -0700"

// pairing connects the items of a feed with the episodes of its show.
type pairing struct {
	items    []*element
	episodes []content.Episode // in the order that the feed must have
	episode  []int             // for each item, its episode or -1
	item     []bool            // for each episode, whether it has an item
	repeats  []int             // for each item, an episode whose GUID another item took, or -1
}

func (p *pairing) pair(item, episode int) {
	p.episode[item], p.item[episode] = episode, true
}

func page(e *content.Episode) content.Page { return e.Pages[e.PrimaryLanguage] }

func (p *pairing) samePage(item, episode int) bool {
	link := p.items[item].first("link").value()
	return link != nil && *link == page(&p.episodes[episode]).URL
}

// match pairs by GUID. The other matches only let a report name the episode:
// its GUID is still wrong, except in a preview without one.
func match(show *content.Show, items []*element, preview bool) *pairing {
	p := &pairing{
		items:    items,
		episodes: slices.Clone(show.Episodes),
		episode:  slices.Repeat([]int{-1}, len(items)),
		item:     make([]bool, len(show.Episodes)),
		repeats:  slices.Repeat([]int{-1}, len(items)),
	}
	slices.SortFunc(p.episodes, func(a, b content.Episode) int {
		return cmp.Or(b.PublishedAt.Compare(a.PublishedAt), cmp.Compare(a.ID, b.ID))
	})
	byGUID := map[string][]int{}
	for i, e := range p.episodes {
		if e.GUID != nil {
			byGUID[e.GUID.Value] = append(byGUID[e.GUID.Value], i)
		}
	}
	// An item with the right link goes first, so that a copied GUID does not take
	// the episode from the item that owns it.
	for _, withLink := range []bool{true, false} {
		for i, item := range items {
			guid := item.first("guid").value()
			if p.episode[i] >= 0 || guid == nil {
				continue
			}
			for _, e := range byGUID[*guid] {
				if !p.item[e] && (!withLink || p.samePage(i, e)) {
					p.pair(i, e)
					break
				}
			}
		}
	}
	// A search through all episodes for each item would take seconds for a
	// long feed of unknown items.
	byURL := map[string][]int{}
	for e := range p.episodes {
		if !p.item[e] {
			url := page(&p.episodes[e]).URL
			byURL[url] = append(byURL[url], e)
		}
	}
	for i, item := range items {
		if p.episode[i] >= 0 {
			continue
		}
		if guid := item.first("guid").value(); guid != nil && len(byGUID[*guid]) > 0 {
			p.repeats[i] = byGUID[*guid][0]
		}
		if link := item.first("link").value(); link != nil && len(byURL[*link]) > 0 {
			p.pair(i, byURL[*link][0])
			byURL[*link] = byURL[*link][1:]
		}
	}
	if !preview {
		return p
	}
	// The last item and the last episode without a GUID belong together.
	var left, open []int
	for i, item := range items {
		if p.episode[i] < 0 && item.first("guid") == nil {
			left = append(left, i)
		}
	}
	for e := range p.episodes {
		if !p.item[e] && p.episodes[e].GUID == nil {
			open = append(open, e)
		}
	}
	if len(left) == 1 && len(open) == 1 {
		p.pair(left[0], open[0])
	}
	return p
}

// misplaced returns the items outside the longest run that is in order, so that
// one moved item gives one report and not one for each item after it.
func (p *pairing) misplaced() []bool {
	previous := make([]int, len(p.items))
	out := make([]bool, len(p.items))
	// runs[k] has the items that end a run of k+1, in the order of the feed.
	// Their episodes fall, or one of them would continue the run of another. So
	// the last one has the lowest, and these rise with k. Both can be searched,
	// which keeps a long feed fast.
	var runs [][]int
	for i, e := range p.episode {
		if e < 0 {
			continue
		}
		out[i], previous[i] = true, -1
		// The longest run that the item can continue ends in runs[k-1].
		k, _ := slices.BinarySearchFunc(runs, e, func(run []int, e int) int {
			return cmp.Compare(p.episode[run[len(run)-1]], e)
		})
		if k > 0 {
			// The first item there with a lower episode.
			j, _ := slices.BinarySearchFunc(runs[k-1], e, func(j, e int) int {
				return cmp.Compare(e, p.episode[j])
			})
			previous[i] = runs[k-1][j]
		}
		if k == len(runs) {
			runs = append(runs, nil)
		}
		runs[k] = append(runs[k], i)
	}
	if len(runs) == 0 {
		return out
	}
	// Of the longest runs, the one that is complete first.
	for i := runs[len(runs)-1][0]; i >= 0; i = previous[i] {
		out[i] = false
	}
	return out
}

func (c *Checker) items(f *findings, show *content.Show, owner string, items []*element) {
	p := match(show, items, c.preview)
	owned := func(e int) string { return fmt.Sprintf("episode %q of show %q", p.episodes[e].ID, show.ID) }
	misplaced := p.misplaced()
	enclosures := map[string]bool{}
	for i, item := range items {
		field := fmt.Sprintf("item[%d]", i+1)
		who := owner
		if e := cmp.Or(p.episode[i]+1, p.repeats[i]+1) - 1; e >= 0 {
			who = owned(e)
		}
		f.shape(item, itemRule, who, field)
		if p.repeats[i] >= 0 {
			f.add(who, field+".guid", "repeats the GUID of another item")
		}
		if e := p.episode[i]; e >= 0 {
			if misplaced[i] {
				f.add(who, field, "is out of order")
			}
			episode := &p.episodes[e]
			c.item(f, show, episode, who, field, item)
			if p.repeats[i] < 0 {
				c.guid(f, episode, who, field, item.first("guid"))
			}
		} else if p.repeats[i] < 0 {
			f.add(owner, field, "matches no episode of the catalog")
		}
		if address := item.first("enclosure").attr("url"); address != nil {
			// An address that cannot be parsed already differs from the inventory.
			if key, err := media.SameURLKey(*address); err == nil {
				if enclosures[key] {
					f.add(who, field+".enclosure.url", "has the same address as the enclosure of an earlier item")
				}
				enclosures[key] = true
			}
		}
	}
	for e := range p.episodes {
		if !c.preview && p.episodes[e].GUID == nil {
			f.add(owned(e), "podcast.guid", "is missing in the catalog, and a production feed needs it")
		}
		if !p.item[e] {
			f.add(owned(e), "item", "is missing")
		}
	}
}

func (c *Checker) guid(f *findings, e *content.Episode, owner, path string, guid *element) {
	field := path + ".guid"
	if e.GUID == nil {
		// In production the catalog is what is wrong, and it is reported.
		if c.preview {
			f.expect(owner, field, guid.value(), nil, "catalog")
		}
		return
	}
	f.expect(owner, field, guid.value(), &e.GUID.Value, "catalog")
	if guid == nil {
		return
	}
	flag := boolean(e.GUID.IsPermaLink)
	if flag == nil && !e.GUID.IsWebURL() {
		flag = some("false") // an omitted flag would mean true
	}
	f.expect(owner, field+".isPermaLink", guid.attr("isPermaLink"), flag, "catalog")
}

// item compares the values of an item, except its GUID.
func (c *Checker) item(f *findings, show *content.Show, e *content.Episode, owner, path string, item *element) {
	primary := page(e)
	for _, v := range []struct {
		name string
		want *string
	}{
		{"title", &primary.Title},
		{"link", &primary.URL},
		{"pubDate", some(e.PublishedAt.Format(pubDate))},
		{"itunes:episodeType", &e.EpisodeType},
		{"itunes:season", positive(e.Season)},
		{"itunes:episode", positive(e.Episode)},
		{"itunes:duration", number(e.Duration)},
		{"itunes:explicit", boolean(e.EffectiveExplicit)},
	} {
		f.expect(owner, path+"."+v.name, item.first(v.name).value(), v.want, "catalog")
	}
	c.enclosure(f, e, owner, path+".enclosure", item.first("enclosure"))
	bodies(f, owner, path, item)

	for _, n := range []struct {
		name, attr string
		number     *int
		label      string
	}{
		{"podcast:season", "name", e.Season, e.SeasonName},
		{"podcast:episode", "display", e.Episode, e.EpisodeDisplay},
	} {
		field := path + "." + n.name
		if got := item.first(n.name); f.both(owner, field, got, n.number != nil) {
			f.expect(owner, field, got.value(), number(n.number), "catalog")
			f.expect(owner, field+"."+n.attr, got.attr(n.attr), optional(n.label), "catalog")
		}
	}

	artwork, field := item.first("itunes:image"), path+".itunes:image"
	if f.both(owner, field, artwork, e.Artwork != "" && e.Artwork != show.Artwork) {
		if a, ok := c.asset(f, owner, field, e.Artwork); ok {
			f.expect(owner, field+".href", artwork.attr("href"), &a.EffectiveURL, "inventory")
		}
	}
	c.tracks(f, e, owner, path, item)
}

func (c *Checker) enclosure(f *findings, e *content.Episode, owner, field string, enclosure *element) {
	a, ok := c.asset(f, owner, field, e.Audio)
	if !f.both(owner, field, enclosure, true) || !ok {
		return
	}
	f.expect(owner, field+".url", enclosure.attr("url"), &a.EffectiveURL, "inventory")
	if a.Size > 0 {
		f.expect(owner, field+".length", enclosure.attr("length"), some(strconv.FormatInt(a.Size, 10)), "inventory")
	} else {
		f.add(owner, field+".length", "has no positive size in the inventory")
	}
	f.expect(owner, field+".type", enclosure.attr("type"), &a.MIMEType, "inventory")
}

// bodies compares the two forms of the text of an item with each other. What it
// says comes from the rendered page, which is not known here.
func bodies(f *findings, owner, path string, item *element) {
	short, full := item.first("description").value(), item.first("content:encoded").value()
	switch {
	case short == nil && full == nil:
	case short == nil:
		f.add(owner, path+".description", "is missing")
	case full == nil:
		f.add(owner, path+".content:encoded", "is missing")
	case *short != *full:
		f.add(owner, path+".content:encoded", "differs from the description")
	case blank(*short):
		f.add(owner, path+".description", "is blank")
	}
}

// tracks compares the chapters and transcripts. The namespace requires HTTPS, so
// a file at another address has no element.
func (c *Checker) tracks(f *findings, e *content.Episode, owner, path string, item *element) {
	type file struct{ url, mimeType, language, rel string }
	secure := func(field, ref string) (file, bool) {
		a, ok := c.asset(f, owner, field, ref)
		return file{url: a.EffectiveURL, mimeType: a.MIMEType}, ok && media.IsHTTPS(a.EffectiveURL)
	}
	compare := func(got *element, field string, want file) {
		f.expect(owner, field+".url", got.attr("url"), &want.url, "inventory")
		f.expect(owner, field+".type", got.attr("type"), &want.mimeType, "inventory")
	}

	var chapters file
	wanted := false
	if e.Chapters != "" {
		chapters, wanted = secure(path+".podcast:chapters", e.Chapters)
	}
	if got := item.first("podcast:chapters"); f.both(owner, path+".podcast:chapters", got, wanted) {
		compare(got, path+".podcast:chapters", chapters)
	}

	var transcripts []file
	for _, t := range e.Transcripts {
		if want, ok := secure(path+".podcast:transcript", t.Asset); ok {
			want.language, want.rel = t.Language, t.Rel
			transcripts = append(transcripts, want)
		}
	}
	f.inOrder(owner, path+".podcast:transcript", item.all("podcast:transcript"), len(transcripts),
		func(i int, got *element, field string) {
			compare(got, field, transcripts[i])
			f.expect(owner, field+".language", got.attr("language"), &transcripts[i].language, "catalog")
			f.expect(owner, field+".rel", got.attr("rel"), optional(transcripts[i].rel), "catalog")
		})
}
