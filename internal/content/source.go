// Package content validates the pages and data that Hugo has parsed and
// resolves them into the catalog used by templates and feeds.
package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Values of Hugo's own "type" front matter field that select podcast pages.
const (
	ShowPageType    = "podcast-show"
	EpisodePageType = "podcast-episode"
	CreditsPageType = "podcast-credits"
	ArchivePageType = "podcast-archive"
	LinksPageType   = "podcast-links"
	FollowPageType  = "podcast-follow"
)

// Source is the document written by layouts/home.podcastcatalog.html.
type Source struct {
	BaseURL   string          `json:"baseURL"`
	Digest    string          `json:"digest"`    // of Settings and Data
	Languages []Language      `json:"languages"` // in Hugo's order
	Settings  json.RawMessage `json:"settings"`  // params.podcasts
	Data      struct {
		People   map[string]json.RawMessage `json:"people"`
		Licenses map[string]json.RawMessage `json:"licenses"`
		Assets   map[string]json.RawMessage `json:"assets"`
	} `json:"data"`
	Pages []SourcePage `json:"pages"`
}

// Language is a configured Hugo language.
type Language struct {
	Key     string `json:"key"`
	Locale  string `json:"locale"`
	BaseURL string `json:"baseURL"`
	Default bool   `json:"default"`
	Digest  string `json:"digest"` // of Settings and Data as this language sees them
}

// SourcePage is any page of the site, in any language.
type SourcePage struct {
	Path           string    `json:"path"`
	File           string    `json:"file"`
	Language       string    `json:"language"`
	Kind           string    `json:"kind"`
	Type           string    `json:"type"`
	Title          string    `json:"title"`
	PublishDate    time.Time `json:"publishDate"`
	TranslationKey string    `json:"translationKey"`
	Digest         string    `json:"digest"`
	TextDigest     string    `json:"textDigest"`
	Outputs        []struct {
		Format string `json:"format"`
		URL    string `json:"url"`
	} `json:"outputs"`
	Aliases   []string `json:"aliases"`
	Resources []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"resources"`
	Podcast json.RawMessage `json:"podcast"`
}

func (p *SourcePage) name() string { return PageName(p.File, p.Path, p.Language) }

// PageName names a page in diagnostics. A generated page has no file.
func PageName(file, path, language string) string {
	if file == "" {
		return fmt.Sprintf("generated page %s (%s)", path, language)
	}
	return fmt.Sprintf("content file %s (%s)", file, language)
}

// key identifies the page in Catalog.Pages.
func (p *SourcePage) key() string { return p.Language + ":" + p.Path }

func (p *SourcePage) isPodcast() bool {
	return p.Type == ShowPageType || p.Type == EpisodePageType
}

// isCompanion reports whether the page is one of those that a show can have
// besides its own page and those of its episodes.
func (p *SourcePage) isCompanion() bool {
	return p.Type == ArchivePageType || p.Type == LinksPageType || p.Type == FollowPageType
}

// isOwn reports whether a template of this module renders the page.
func (p *SourcePage) isOwn() bool {
	return p.isPodcast() || p.isCompanion() || p.Type == CreditsPageType
}

// url returns the address of the HTML version, or "" if Hugo renders none.
func (p *SourcePage) url() string {
	for _, o := range p.Outputs {
		if o.Format == "html" {
			return o.URL
		}
	}
	return ""
}

// The types below are the authoring format. Hugo lower-cases front matter and
// configuration keys, so decoding relies on case-insensitive field matching.

// Settings is params.podcasts in the site configuration.
type Settings struct {
	Profile string         `json:"profile"` // set by the build helper only
	DataDir string         `json:"dataDir"` // likewise
	License *LicenseChoice `json:"license"`
	Media   MediaSettings  `json:"media"`
}

// MediaSettings are the site-wide defaults for assets.
type MediaSettings struct {
	Root string `json:"root"`
	Mode string `json:"mode"`
	S3   struct {
		PublicBaseURL string `json:"publicBaseURL"`
		Prefix        string `json:"prefix"`
	} `json:"s3"`
}

type showFields struct {
	ID              string         `json:"id"`
	GUID            string         `json:"guid"`
	FeedLanguage    string         `json:"feedLanguage"`
	SpokenLanguages []string       `json:"spokenLanguages"`
	Author          string         `json:"author"`
	Owner           *Owner         `json:"owner"`
	Copyright       string         `json:"copyright"`
	Explicit        *bool          `json:"explicit"`
	ShowType        string         `json:"showType"`
	Categories      []Category     `json:"categories"`
	Artwork         *AssetField    `json:"artwork"`
	Banner          *AssetField    `json:"banner"`
	Credits         []creditField  `json:"credits"`
	License         *LicenseChoice `json:"license"`
	Platforms       []Link         `json:"platforms"`
	Social          []Link         `json:"social"`
	Fediverse       *Fediverse     `json:"fediverse"`
	FeedPath        string         `json:"feedPath"`
	Hubs            []string       `json:"hubs"`
	InlineChapters  string         `json:"inlineChapters"`
	Medium          string         `json:"medium"`
	Locked          *lockedField   `json:"locked"`
	UpdateFrequency string         `json:"updateFrequency"`
	Txt             []Txt          `json:"txt"`
	Funding         []Funding      `json:"funding"`
	Seasons         []seasonField  `json:"seasons"`
	Trailers        []trailerField `json:"trailers"`
}

type episodeFields struct {
	ID              string            `json:"id"`
	GUID            *GUID             `json:"guid"`
	EpisodeType     string            `json:"episodeType"`
	Season          *int              `json:"season"`
	Episode         *int              `json:"episode"`
	EpisodeDisplay  string            `json:"episodeDisplay"`
	Duration        *int              `json:"duration"`
	Explicit        *bool             `json:"explicit"`
	SpokenLanguages []string          `json:"spokenLanguages"`
	Audio           *AssetField       `json:"audio"`
	Artwork         *AssetField       `json:"artwork"`
	Banner          *AssetField       `json:"banner"`
	Chapters        *AssetField       `json:"chapters"`
	InlineChapters  string            `json:"inlineChapters"`
	Transcripts     []transcriptField `json:"transcripts"`
	Credits         []creditField     `json:"credits"`
	License         *LicenseChoice    `json:"license"`
	Platforms       []Link            `json:"platforms"`
	Discussion      *Discussion       `json:"discussion"`
	Txt             []Txt             `json:"txt"`
	Funding         []Funding         `json:"funding"`
}

type seasonField struct {
	Number *int   `json:"number"` // required; 0 is a season too
	Name   string `json:"name"`
}

// trailerField has either an ID and audio of its own or the ID of an episode.
type trailerField struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Episode string      `json:"episode"`
	Audio   *AssetField `json:"audio"`
	Date    string      `json:"date"`
	Season  *int        `json:"season"`
}

type lockedField struct {
	Value yesNo  `json:"value"`
	Owner string `json:"owner"`
}

// UnmarshalJSON accepts the value alone and the object form.
func (l *lockedField) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] != '{' {
		return json.Unmarshal(b, &l.Value)
	}
	type object lockedField
	return decode(b, (*object)(l))
}

// yesNo is "yes" or "no". Some YAML and TOML forms of these words are booleans.
type yesNo string

// UnmarshalJSON never repeats the value, which may be a misplaced address.
func (y *yesNo) UnmarshalJSON(b []byte) error {
	switch string(b) {
	case `"yes"`, "true":
		*y = "yes"
	case `"no"`, "false":
		*y = "no"
	case `""`, "null":
	default:
		return errors.New(`locked: must be "yes" or "no", or a map with value and owner`)
	}
	return nil
}

type personFields struct {
	Name   string            `json:"name"`
	Names  map[string]string `json:"names"`
	URL    string            `json:"url"`
	Avatar *AssetField       `json:"avatar"`
	Social []Link            `json:"social"`
}

type licenseFields struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Identifier string `json:"identifier"` // public name for feeds
}

// LicenseChoice selects a license from the site data or opts out of an
// inherited one.
type LicenseChoice struct {
	ID          string `json:"id"`
	Attribution string `json:"attribution"`
	Exceptions  string `json:"exceptions"`
	// Terms name a public text that states the exceptions, for feeds.
	Terms  *LicenseTerms `json:"terms"`
	OptOut bool          `json:"optOut"`
}

type creditField struct {
	Person string   `json:"person"`
	Group  string   `json:"group"`
	Roles  []string `json:"roles"`
}

// Asset declares one media file.
type Asset struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Mode        string `json:"mode"`
	LegacyURL   string `json:"legacyURL"`
}

// AssetField is an inline Asset or a reference to a shared one. A plain string
// is short for an inline asset with only a source.
type AssetField struct {
	Ref string `json:"ref"`
	Asset
}

// UnmarshalJSON accepts the string and the object form.
func (a *AssetField) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &a.Source)
	}
	type object AssetField
	return decode(b, (*object)(a))
}

type transcriptField struct {
	Ref string `json:"ref"`
	Asset
	Language string `json:"language"`
	Format   string `json:"format"`
	Rel      string `json:"rel"`
}

// UnmarshalJSON accepts a plain string as an episode GUID without a flag.
func (g *GUID) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &g.Value)
	}
	if len(b) > 0 && b[0] != '{' {
		// Hugo has already converted the value, so its original form is lost.
		return errors.New("guid: must be a string or a map with value and isPermaLink (quote the value)")
	}
	type object GUID
	return decode(b, (*object)(g))
}

// decode is a strict decoder: a misspelled field is an error. Messages name
// fields and types but never repeat values.
func decode(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	err := d.Decode(target)
	if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		field := te.Field
		if field == "" {
			field = "value"
		}
		value, _, _ := strings.Cut(te.Value, " ")
		return fmt.Errorf("%s: unexpected %s; expected %s", field, value, typeName(te.Type.Kind().String()))
	}
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("unexpected data after the value")
	}
	return nil
}

func typeName(kind string) string {
	switch kind {
	case "int":
		return "a whole number"
	case "bool":
		return "true or false"
	case "slice":
		return "a list"
	case "struct", "map":
		return "a map of fields"
	case "string":
		return "a string (quote the value)"
	}
	return kind
}
