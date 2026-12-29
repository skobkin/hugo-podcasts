package feedcheck

import (
	"fmt"
	"slices"
)

// rule says what may be at one place of a feed. The world is closed: the module
// writes a fixed set of elements, so anything else is a mistake.
type rule struct {
	many     bool // may appear more than once
	text     bool
	attrs    []string
	children map[string]rule
}

var (
	textOnly  = rule{text: true}
	noContent = []string{"url", "length", "type"}
)

// Elements that both the channel and an item can have.
func shared(own map[string]rule) map[string]rule {
	for name, r := range map[string]rule{
		"title":           textOnly,
		"link":            textOnly,
		"description":     textOnly,
		"itunes:explicit": textOnly,
		"itunes:image":    {attrs: []string{"href"}},
		"podcast:person":  {many: true, text: true, attrs: []string{"role", "group", "img", "href"}},
		"podcast:license": {text: true, attrs: []string{"url"}},
		"podcast:funding": {many: true, text: true, attrs: []string{"url"}},
		"podcast:txt":     {many: true, text: true, attrs: []string{"purpose"}},
	} {
		own[name] = r
	}
	return own
}

var rssRule = rule{attrs: []string{"version"}, children: map[string]rule{"channel": {children: shared(map[string]rule{
	"language":  textOnly,
	"copyright": textOnly,
	"atom:link": {many: true, attrs: []string{"rel", "href", "type"}},
	"image": {children: map[string]rule{
		"url": textOnly, "title": textOnly, "link": textOnly,
	}},
	"itunes:author": textOnly,
	"itunes:owner": {children: map[string]rule{
		"itunes:name": textOnly, "itunes:email": textOnly,
	}},
	"itunes:type": textOnly,
	"itunes:category": {many: true, attrs: []string{"text"}, children: map[string]rule{
		"itunes:category": {many: true, attrs: []string{"text"}},
	}},
	"category":                {many: true, text: true},
	"itunes:block":            textOnly,
	"podcast:guid":            textOnly,
	"podcast:medium":          textOnly,
	"podcast:locked":          {text: true, attrs: []string{"owner"}},
	"podcast:updateFrequency": textOnly,
	"podcast:trailer":         {many: true, text: true, attrs: append([]string{"pubdate", "season"}, noContent...)},
	"item":                    {many: true},
})}}}

var itemRule = rule{children: shared(map[string]rule{
	"guid":                   {text: true, attrs: []string{"isPermaLink"}},
	"pubDate":                textOnly,
	"content:encoded":        textOnly,
	"enclosure":              {attrs: noContent},
	"itunes:episodeType":     textOnly,
	"itunes:season":          textOnly,
	"itunes:episode":         textOnly,
	"itunes:duration":        textOnly,
	"podcast:season":         {text: true, attrs: []string{"name"}},
	"podcast:episode":        {text: true, attrs: []string{"display"}},
	"podcast:socialInteract": {attrs: []string{"protocol", "uri"}},
	"podcast:chapters":       {attrs: []string{"url", "type"}},
	"podcast:transcript":     {many: true, attrs: []string{"url", "type", "language", "rel"}},
})}

// shape compares an element and all below it with a rule. Items are left out:
// their reports name the episode, which is known only after matching.
func (f *findings) shape(e *element, r rule, owner, path string) {
	if !r.text && !blank(string(e.text)) {
		f.add(owner, path, "has text where a feed of this module has none, at line %d", e.line)
	}
	for _, a := range e.attrs {
		if !slices.Contains(r.attrs, a.name) {
			f.add(owner, path, "has an attribute that a feed of this module cannot have here, at line %d", e.line)
		}
	}
	count := map[string]int{}
	for _, c := range e.children {
		child, ok := r.children[c.name]
		if !ok {
			f.add(owner, path, "has an element that a feed of this module cannot have here, at line %d", c.line)
			continue
		}
		count[c.name]++
		field := path + "." + c.name
		if path == "rss" {
			field = c.name
		}
		switch {
		case child.many:
			field = fmt.Sprintf("%s[%d]", field, count[c.name])
		case count[c.name] > 1:
			f.add(owner, field, "appears more than once")
			continue
		}
		if c.name != "item" {
			f.shape(c, child, owner, field)
		}
	}
}
