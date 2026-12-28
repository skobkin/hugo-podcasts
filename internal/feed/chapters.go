package feed

import (
	"fmt"
	"html"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

// withChapters appends the visible chapters to the body of an item as lines of
// "00:03:31 Title", for apps that do not read chapters files.
func withChapters(body string, chapters []tracks.Chapter) string {
	var lines []string
	for _, c := range chapters {
		if c.Hidden {
			continue
		}
		title := strings.Join(strings.Fields(c.Title), " ")
		if content.IsBlank(title) {
			title = fmt.Sprintf("#%d", len(lines)+1)
		}
		s := int(c.Start) // rounded down, as a start is never negative
		lines = append(lines, fmt.Sprintf("%02d:%02d:%02d %s", s/3600, s/60%60, s%60, html.EscapeString(title)))
	}
	if len(lines) == 0 {
		return body
	}
	list := "<p>" + strings.Join(lines, "<br>\n") + "</p>"
	if body == "" {
		return list
	}
	return body + "\n" + list
}
