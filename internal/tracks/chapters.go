package tracks

import (
	"fmt"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// ParseChapters checks a file in the JSON Chapters format. The chapters are
// valid only without problems.
func ParseChapters(b []byte) ([]Chapter, []string) {
	if p := checkUTF8(b); p != "" {
		return nil, []string{p}
	}
	var l list
	chapters := parseChapters(b, &l)
	if problems := l.result("problem"); len(problems) > 0 {
		return nil, problems
	}
	return chapters, nil
}

// ChaptersBeyond reports the chapters with a time after the end of an episode
// that lasts duration seconds.
func ChaptersBeyond(chapters []Chapter, duration int) []string {
	var l list
	for i, c := range chapters {
		beyond(&l, position("chapter", i+1, 0), c.Start, c.End, duration)
	}
	return l.result("problem")
}

func parseChapters(b []byte, l *list) []Chapter {
	root := decodeFile(b, "1.2.0", l)
	if root == nil {
		return nil
	}
	for _, name := range []string{"author", "title", "podcastName", "description", "fileName"} {
		stringField(root, name, "", l)
	}
	boolField(root, "waypoints", "", l)

	var chapters []Chapter
	var previous float64
	for i, raw := range array(root, "chapters", l) {
		pos := fmt.Sprintf("chapter %d: ", i+1)
		o, ok := asObject(raw)
		if !ok {
			l.add("%smust be an object", pos)
			continue
		}
		var c Chapter
		start := startTime(o, pos, l)
		c.End = timeField(o, "endTime", pos, l)
		if start != nil {
			c.Start = *start
			if c.Start < previous {
				l.add("%sstarts at %s, before the chapter above it; put the chapters in the order of their starts", pos, clock(c.Start))
			}
			previous = c.Start
			if c.End != nil && *c.End <= c.Start {
				l.add("%sendTime %s must be later than startTime %s", pos, clock(*c.End), clock(c.Start))
			}
		}
		if title, ok := stringField(o, "title", pos, l); ok {
			c.Title = title
			if err := content.CheckText(title); err != nil {
				l.add("%stitle %v", pos, err)
			}
		}
		if toc, ok := boolField(o, "toc", pos, l); ok {
			c.Hidden = !toc
		}
		for _, name := range []string{"img", "url"} {
			if link, ok := stringField(o, name, pos, l); ok && link != "" {
				if err := media.CheckReference(link); err != nil {
					l.add("%s%s %v", pos, name, err)
				}
			}
		}
		checkLocation(o, pos, l)
		chapters = append(chapters, c)
	}
	return chapters
}

func checkLocation(chapter object, pos string, l *list) {
	raw := chapter.field("location")
	if raw == nil {
		return
	}
	location, ok := asObject(raw)
	if !ok {
		l.add("%slocation must be an object", pos)
		return
	}
	for _, name := range []string{"name", "geo"} {
		if s, ok := asString(location.field(name)); !ok || s == "" {
			l.add("%slocation.%s must be a non-empty string", pos, name)
		}
	}
}
