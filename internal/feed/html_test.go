package feed

import (
	"strings"
	"testing"
)

const (
	siteBase = "https://site.example.org/radio/"
	pageURL  = siteBase + "@show/episodes/one/"
)

func convert(t *testing.T, source string, slash slashMode) (string, error) {
	t.Helper()
	resolve, err := newResolver(pageURL, siteBase, slash)
	if err != nil {
		t.Fatal(err)
	}
	return standalone(source, resolve)
}

func TestStandalone(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ source, want string }{
		"nothing to do": {
			"<p>1 > 2 &amp; <B Class=x>\"ü\"</B> <br/> <a href='https://e.example/?a=1&b=2'>x</a> &copy</p>",
			"<p>1 > 2 &amp; <B Class=x>\"ü\"</B> <br/> <a href='https://e.example/?a=1&b=2'>x</a> &copy</p>",
		},
		"no markup": {"1 < 2 <<!-- x -->a <", "1 &lt; 2 &lt;a &lt;"},
		"relative":  {`<a href="../two/">`, `<a href="https://site.example.org/radio/@show/episodes/two/">`},
		"root":      {`<a href="/radio/about/">`, `<a href="https://site.example.org/radio/about/">`},
		"host":      {`<img src="//cdn.example.net/a.png">`, `<img src="https://cdn.example.net/a.png">`},
		"fragment":  {`<a href="#fn:1">1</a>`, `<a href="` + pageURL + `#fn:1">1</a>`},
		"query": {
			`<a href="s?a=1+2&amp;b=%2B&copy=3">`, `<a href="` + pageURL + `s?a=1+2&amp;b=%2B&amp;copy=3">`,
		},
		"path encoding": {`<a href="a b/ü%2B+.mp3">`, `<a href="` + pageURL + `a%20b/%C3%BC%2B+.mp3">`},
		"quotes":        {`<a title='>"' href=x data-y = "1">`, `<a title='>"' href="` + pageURL + `x" data-y = "1">`},
		"single quotes": {`<a href='"x"'>`, `<a href="` + pageURL + `%22x%22">`},
		"unquoted":      {`<img src=a.png><img src=b.png alt>`, `<img src="` + pageURL + `a.png"><img src="` + pageURL + `b.png" alt>`},
		"other schemes": {
			`<a href="mailto:a%zz@example.org">m</a><img src="data:image/png;base64,AA==">`,
			`<a href="mailto:a%zz@example.org">m</a><img src="data:image/png;base64,AA==">`,
		},
		"colon in a path": {`<a href="./a:b">`, `<a href="` + pageURL + `a:b">`},
		"srcset": {
			`<img srcset="a.png 1x,/b,c.png 2x, https://e.example/d.png">`,
			`<img srcset="` + pageURL + `a.png 1x, https://site.example.org/b,c.png 2x, https://e.example/d.png">`,
		},
		"empty in a drawing": {
			`<svg><title/><style/><script href=x /><g/></svg>a<style>p{}</style>b<math><title/></math>`,
			`<svg><title/><g/></svg>ab<math><title/></math>`,
		},
		"not empty in a drawing": {
			`<svg><title>A</title><script href=x/>1</script><style>p{}</style></svg>`,
			`<svg><title>A</title></svg>`,
		},
		"slash outside a drawing": {
			`<svg/><svg></svg>a<style/>p{}</style>b<title/><a href="x"></title>`,
			`<svg/><svg></svg>ab<title/><a href="x"></title>`,
		},
		"absolute srcset":   {`<img srcset="https://e.example/a.png  1x">`, `<img srcset="https://e.example/a.png  1x">`},
		"embedded":          {`<video poster=p.png><source src=v.mp4></video>`, `<video poster="` + pageURL + `p.png"><source src="` + pageURL + `v.mp4"></video>`},
		"object":            {`<object data="x.pdf"></object><i data="x">`, `<object data="` + pageURL + `x.pdf"></object><i data="x">`},
		"drawing":           {`<svg><path id="a"/><use href="#a"/></svg>`, `<svg><path id="a"/><use href="#a"/></svg>`},
		"removed":           {"a<script>if (a</b/) \"</p>\"</SCRIPT >b<style>p{}</style>c<!-- <a href=x> -->d<!-->e<!--->f<?x?>g<!X>h</ >i", "abcdefghi"},
		"text elements":     {`<textarea><a href="x"></textarea><a href="/">`, `<textarea><a href="x"></textarea><a href="https://site.example.org/">`},
		"escaped markup":    {`<code>&lt;a href="x"&gt;</code>`, `<code>&lt;a href="x"&gt;</code>`},
		"line endings":      {"a\r\nb\rc\n", "a\nb\nc"},
		"only invisible":    {" <!-- raw HTML omitted -->\n", ""},
		"timestamps, lists": {"<ul>\n<li>01:02:03 “Q” ]]> R</li>\n</ul>", "<ul>\n<li>01:02:03 “Q” ]]> R</li>\n</ul>"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := convert(t, tc.source, slashIsRoot)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
			if again, err := convert(t, got, slashIsRoot); err != nil || again != got {
				t.Errorf("a second time: %v\n%s", err, again)
			}
		})
	}
}

func TestStandaloneErrors(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"a <!-- b":               "comment",
		"<script>x":              "<script>",
		"<style>x</styles>":      "<style>",
		"<p>x<a href=\"y":        "within the tag <a",
		"<a href='y'":            "within the tag <a",
		"<a href=":               "within the tag <a",
		"<a href=y":              "within the tag <a",
		"<a hr":                  "within the tag <a",
		"<a":                     "within the tag <a",
		"<!DOCTYPE":              "declaration",
		`<a href="a%zz">`:        "a%zz",
		`<img srcset="a%zz 1x">`: "a%zz",
	} {
		if got, err := convert(t, source, slashIsRoot); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %q, %v; want an error with %q", source, got, err, want)
		}
	}
}

// With canonifyURLs or relativeURLs, Hugo reads a leading slash as the base URL.
func TestSlashIsBase(t *testing.T) {
	t.Parallel()
	const source = `<a href="/about/"><a href="//e.example/"><a href="x"><a href="/a&#11;b%2B">`
	want := `<a href="` + siteBase + `about/"><a href="https://e.example/"><a href="` + pageURL + `x"><a href="` + siteBase + `a%0Bb%2B">`
	for _, slash := range []slashMode{slashIsBase, slashIsInBase} {
		if got, err := convert(t, source, slash); err != nil || got != want {
			t.Errorf("got %s, %v\nwant %s", got, err, want)
		}
	}
}

// The path of the base URL is "/radio/".
func TestSlashWithBasePath(t *testing.T) {
	t.Parallel()
	const host = "https://site.example.org"
	for source, want := range map[string][3]string{ // by slashMode
		`<a href="/radio/a">`:      {`<a href="` + host + `/radio/a">`, `<a href="` + host + `/radio/radio/a">`, `<a href="` + host + `/radio/a">`},
		`<a href="/radiostation">`: {`<a href="` + host + `/radiostation">`, `<a href="` + host + `/radio/radiostation">`, `<a href="` + host + `/radio/radiostation">`},
		`<img srcset="/radio/a 1x, /b 2x">`: {
			`<img srcset="` + host + `/radio/a 1x, ` + host + `/b 2x">`,
			`<img srcset="` + host + `/radio/radio/a 1x, ` + host + `/radio/b 2x">`,
			`<img srcset="` + host + `/radio/a 1x, ` + host + `/radio/b 2x">`,
		},
	} {
		for slash, want := range want {
			if got, err := convert(t, source, slashMode(slash)); err != nil || got != want {
				t.Errorf("mode %d: got %s, %v\nwant %s", slash, got, err, want)
			}
		}
	}
	// Hugo changes none of these, so they keep the meaning they have in HTML.
	for _, start := range []string{`<video poster="`, `<q cite="`, `<object data="`, `<td background="`, `<img longdesc="`, `<img srcset="//e.example/a 1x, `} {
		for _, slash := range []slashMode{slashIsRoot, slashIsBase, slashIsInBase} {
			want := strings.Replace(start, `"//`, `"https://`, 1) + host + `/radio/a">`
			if got, err := convert(t, start+`/radio/a">`, slash); err != nil || got != want {
				t.Errorf("mode %d: got %s, %v\nwant %s", slash, got, err, want)
			}
		}
	}
}

func TestUnescapeAttribute(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"a&amp;b": "a&b", "a&ampb": "a&ampb", "a&amp": "a&", "?a&copy=1": "?a&copy=1", "&copy;=1": "©=1",
		"&#38;&#x26;&#38x": "&&&x", "&nosuch;": "&nosuch;", "&notit;": "&notit;", "&hearts": "&hearts", "&semi;": ";", "& &": "& &",
	} {
		if got := unescapeAttribute(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
}

// FuzzStandalone looks for input that panics or gives another result the second
// time, which would mean that the output was read in another way.
func FuzzStandalone(f *testing.F) {
	for _, s := range []string{`<a href="x">`, "<a b='", "<a =/>", "<!--", "</", "<script></script", `<img srcset=",a 1x,,">`, "<a href=&amp&>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, source string) {
		once, err := convert(t, source, slashIsRoot)
		if err != nil {
			return
		}
		if twice, err := convert(t, once, slashIsRoot); err != nil || twice != once {
			t.Errorf("%q\nonce  %q\ntwice %q, %v", source, once, twice, err)
		}
	})
}
