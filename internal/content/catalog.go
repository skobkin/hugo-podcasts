package content

import (
	"cmp"
	"strings"
	"time"
)

// CatalogSchema and CatalogVersion identify the format of the catalog file.
const (
	CatalogSchema  = "hugo-podcasts/catalog"
	CatalogVersion = 1
)

// Catalog is the resolved content model. Inheritance, defaults and ordering are
// already applied. Assets appear as references into the media inventory.
type Catalog struct {
	Schema    string             `json:"schema"`
	Version   int                `json:"version"`
	Profile   string             `json:"profile"`
	BaseURL   string             `json:"baseURL"`
	Digest    string             `json:"digest"`    // of settings and data, to detect stale catalogs
	MediaRoot string             `json:"mediaRoot"` // relative to the site directory
	People    map[string]Person  `json:"people"`    // only credited people
	Shows     []Show             `json:"shows"`     // ordered by ID
	Pages     map[string]PageRef `json:"pages"`     // keyed by "<language>:<page path>"

	Contributors []Contributor `json:"contributors,omitempty"` // ordered by person ID
	CreditsIndex *PageSet      `json:"creditsIndex,omitempty"` // absent if the site has none
}

// PageRef connects a Hugo page to its show and episode. The other pages of a
// show have no episode, and the pages of the credits index have neither.
type PageRef struct {
	Show    string `json:"show,omitempty"`
	Episode string `json:"episode,omitempty"`
	Digest  string `json:"digest"` // of the front matter, to detect stale catalogs
	// TextDigest is that of the authored text, to detect stale feeds.
	TextDigest string `json:"textDigest,omitempty"`
}

// Page is one translation of a show or an episode.
type Page struct {
	Path  string `json:"path"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// Show is a podcast.
type Show struct {
	ID              string          `json:"id"`
	GUID            string          `json:"guid,omitempty"`
	PrimaryLanguage string          `json:"primaryLanguage"`
	Pages           map[string]Page `json:"pages"`
	FeedLanguage    string          `json:"feedLanguage"`
	SpokenLanguages []string        `json:"spokenLanguages"`
	Author          string          `json:"author,omitempty"`
	Owner           *Owner          `json:"owner,omitempty"`
	Copyright       string          `json:"copyright,omitempty"`
	Explicit        *bool           `json:"explicit"` // null if not stated
	ShowType        string          `json:"showType"`
	Categories      []Category      `json:"categories,omitempty"`
	Artwork         string          `json:"artwork,omitempty"`
	Banner          string          `json:"banner,omitempty"`
	Credits         []Credit        `json:"credits,omitempty"`
	License         *License        `json:"license,omitempty"`
	Platforms       []Link          `json:"platforms,omitempty"`
	Social          []Link          `json:"social,omitempty"`
	Fediverse       *Fediverse      `json:"fediverse,omitempty"` // for pages only
	Archive         *PageSet        `json:"archive,omitempty"`   // all episodes
	Links           *PageSet        `json:"links,omitempty"`     // where to listen and follow
	Follow          *PageSet        `json:"follow,omitempty"`    // how to follow in the Fediverse
	Feed            Feed            `json:"feed"`
	InlineChapters  string          `json:"inlineChapters"`
	Medium          string          `json:"medium,omitempty"` // absent if not stated
	Locked          *Locked         `json:"locked,omitempty"` // likewise
	UpdateFrequency string          `json:"updateFrequency,omitempty"`
	Txt             []Txt           `json:"txt,omitempty"`
	Funding         []Funding       `json:"funding,omitempty"`
	Trailers        []Trailer       `json:"trailers,omitempty"` // in the written order
	Episodes        []Episode       `json:"episodes"`           // newest first
}

// Episode is one logical episode, regardless of its number of translations.
type Episode struct {
	ID                string          `json:"id"`
	GUID              *GUID           `json:"guid,omitempty"` // absent only in previews
	PrimaryLanguage   string          `json:"primaryLanguage"`
	Pages             map[string]Page `json:"pages"`
	PublishedAt       time.Time       `json:"publishedAt"`
	EpisodeType       string          `json:"episodeType"`
	Season            *int            `json:"season,omitempty"`
	SeasonName        string          `json:"seasonName,omitempty"` // from the seasons of the show
	Episode           *int            `json:"episode,omitempty"`
	EpisodeDisplay    string          `json:"episodeDisplay,omitempty"` // text to show instead of the number
	Duration          *int            `json:"duration,omitempty"`       // seconds
	Explicit          *bool           `json:"explicit"`                 // null if not stated
	EffectiveExplicit *bool           `json:"effectiveExplicit"`        // falls back to the show
	SpokenLanguages   []string        `json:"spokenLanguages"`
	Audio             string          `json:"audio"`
	Artwork           string          `json:"artwork,omitempty"`
	Banner            string          `json:"banner,omitempty"`
	Chapters          string          `json:"chapters,omitempty"`
	InlineChapters    string          `json:"inlineChapters"`
	Transcripts       []Transcript    `json:"transcripts,omitempty"`
	Credits           []Credit        `json:"credits,omitempty"`
	License           *License        `json:"license,omitempty"`
	Platforms         []Link          `json:"platforms,omitempty"`
	Discussion        *Discussion     `json:"discussion,omitempty"`
	Txt               []Txt           `json:"txt,omitempty"`
	Funding           []Funding       `json:"funding,omitempty"`
}

// GUID is a public item identifier, kept exactly as written.
type GUID struct {
	Value       string `json:"value"`
	IsPermaLink *bool  `json:"isPermaLink,omitempty"` // absent if not stated
}

// Owner is the contact for a feed.
type Owner struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// Locked says whether other hosting platforms may import the feed.
type Locked struct {
	Value string `json:"value"`           // "yes" or "no"
	Owner string `json:"owner,omitempty"` // public email address, only as stated
}

// Txt is a free-form record for a service, such as a verification code. The value
// is kept exactly as written.
type Txt struct {
	Purpose string `json:"purpose,omitempty"`
	Value   string `json:"value"`
}

// Funding is a donation or membership link with its text.
type Funding struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

// Trailer is a trailer of the show or of a season. It is not an episode, but its
// audio may be that of one.
type Trailer struct {
	Title       string    `json:"title"`
	Audio       string    `json:"audio"`
	PublishedAt time.Time `json:"publishedAt"`
	Season      *int      `json:"season,omitempty"`
}

// Category is a feed category with optional subcategories.
type Category struct {
	Name          string   `json:"name"`
	Subcategories []string `json:"subcategories,omitempty"`
}

// Person is a contributor.
type Person struct {
	Name   string            `json:"name"`
	Names  map[string]string `json:"names,omitempty"` // by Hugo language key
	URL    string            `json:"url,omitempty"`
	Avatar string            `json:"avatar,omitempty"`
	Social []Link            `json:"social,omitempty"`
}

// NameIn returns the name in a Hugo language, or the default name.
func (p Person) NameIn(language string) string {
	return cmp.Or(p.Names[strings.ToLower(language)], p.Name)
}

// Credit is one role of one person.
type Credit struct {
	Person string `json:"person"`
	Group  string `json:"group,omitempty"`
	Role   string `json:"role"`
}

// Contributor lists where one person is credited. It repeats the credits of
// shows and episodes by person, so that templates need not search all of them.
type Contributor struct {
	Person string        `json:"person"`
	Shows  []Appearances `json:"shows"` // in the order of Catalog.Shows
}

// Appearances are the credits of one person in one show.
type Appearances struct {
	Show     string              `json:"show"`
	Credits  []Credit            `json:"credits,omitempty"`  // of the show itself; often none
	Episodes []EpisodeAppearance `json:"episodes,omitempty"` // in the order of Show.Episodes
}

// EpisodeAppearance is the part of one person in one episode.
type EpisodeAppearance struct {
	Episode string   `json:"episode"`
	Credits []Credit `json:"credits"`
}

// Fediverse is the account of a show on a server such as Mastodon. Neither value
// is derived from the other.
type Fediverse struct {
	Handle  string `json:"handle"` // "@user@host"
	Profile string `json:"profile"`
}

// PageSet is a page that the site may have in several languages, such as the one
// which lists all contributors.
type PageSet struct {
	PrimaryLanguage string          `json:"primaryLanguage"` // for languages without a page
	Pages           map[string]Page `json:"pages"`
}

// License is the license in effect.
type License struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	Attribution string `json:"attribution,omitempty"`
	Exceptions  string `json:"exceptions,omitempty"`
	// Language is that of the page or site which states the two texts above.
	Language string `json:"language,omitempty"`
	// Declaration is the machine-readable form for feeds. It is absent if the
	// license has none, or if it would also cover the exceptions.
	Declaration *LicenseTerms `json:"declaration,omitempty"`
}

// LicenseTerms name a license in public, unlike the ID in the site data.
type LicenseTerms struct {
	Identifier string `json:"identifier"`
	URL        string `json:"url,omitempty"`
}

// Link is a profile or a listening platform.
type Link struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Platform string `json:"platform,omitempty"`
}

// Discussion separates the protocol identifier of a thread from the address to
// open in a browser.
type Discussion struct {
	RootURI string `json:"rootURI,omitempty"`
	URL     string `json:"url,omitempty"`
	// Protocol is stated only if RootURI is a post that apps can read with it.
	Protocol string `json:"protocol,omitempty"`
}

// Transcript is a reference to a transcript file.
type Transcript struct {
	Asset    string `json:"asset"`
	Language string `json:"language"`
	Format   string `json:"format"`
	Rel      string `json:"rel,omitempty"` // "captions" or empty
}

// Feed says where the feed of a show is published.
type Feed struct {
	Path string   `json:"path"` // raw output path relative to the site root
	URL  string   `json:"url"`
	Hubs []string `json:"hubs,omitempty"` // WebSub hubs to announce
}
