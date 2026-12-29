package media

import (
	"strings"
	"testing"
)

func TestSignedAddresses(t *testing.T) {
	const secret = "hunter2"
	for name, check := range map[string]func(string) error{"CheckLink": CheckLink, "CheckReference": CheckReference} {
		for _, query := range []string{
			"X-Amz-Signature=" + secret,
			"X-Amz-Algorithm=a&amp;X-Amz-Signature=" + secret,
			"v=1;sig=" + secret,
			"sig=" + secret + "%",
			"%73ig=" + secret,
		} {
			err := check("https://example.org/a.png?" + query)
			if err == nil || !strings.Contains(err.Error(), "signed") || strings.Contains(err.Error(), secret) {
				t.Errorf("%s with %q = %v", name, query, err)
			}
		}
		for _, query := range []string{"", "a=1;b=2&amp;c=3", "design=1&q=sig"} {
			if err := check("https://example.org/a.png?" + query); err != nil {
				t.Errorf("%s with %q = %v", name, query, err)
			}
		}
	}
}

// Legacy addresses are kept as they were published, unlike those inside a file.
func TestBrokenEscapesAndSpaces(t *testing.T) {
	const secret = "hunter2"
	const base = "https://example.org/"
	if err := CheckLink(base + "a?c=%"); err != nil {
		t.Errorf("CheckLink = %v", err)
	}
	for want, addresses := range map[string][]string{
		"valid escape": {
			base + secret + "%", base + "%zz" + secret, base + "?c=" + secret + "%", base + "?c=%2&d=" + secret,
			base + "?c=%zz" + secret, base + "?%%41=" + secret, base + "#" + secret + "%2", "mailto:" + secret + "%@example.org",
		},
		"white space": {
			" " + base + secret, base + secret + " ", "\t" + base + secret, base + secret + "\n",
			base + "?q=" + secret + "\u00a0", "mailto:" + secret + " ",
		},
	} {
		for _, address := range addresses {
			err := CheckReference(address)
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), secret) {
				t.Errorf("%q = %v, want %q", address, err, want)
			}
		}
	}
	for _, address := range []string{
		base + "a%20b?c=%D0%B1&d=%d0%b1#%2F", base + "путь?запрос=да#тут", base + "a b?c=d e",
		"mailto:a%40b@example.org?subject=a b",
	} {
		if err := CheckReference(address); err != nil {
			t.Errorf("%q = %v", address, err)
		}
	}
}

func TestSameURLKey(t *testing.T) {
	key := func(raw string) string {
		t.Helper()
		k, err := SameURLKey(raw)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		return k
	}
	const base = "https://example.org"
	for _, p := range [][2]string{
		{base + "/a.mp3", "HTTPS://EXAMPLE.ORG:443/a.mp3#t=10"},
		{base + "/a.mp3", base + ":/a.mp3"},
		{"http://example.org", "http://example.org:80/"},
		{base + "/A-z_0.~", base + "/%41%2D%7a%5F%30%2e%7E"},
		{base + "/a%2fb%c3%a9", base + "/a%2Fb%C3%A9"},
		{base + "/a?x=%41%2f", base + "/a?x=A%2F"},
		{base + "/a/c", base + "/a/./b/../c"},
		{base + "/a/c", base + "/a/b/%2e%2E/c"},
		{base + "/a/", base + "/a/b/%2e."},
		{base + "/a%2Fb/c", base + "/x/../a%2Fb/c"},
	} {
		if key(p[0]) != key(p[1]) {
			t.Errorf("%q and %q should be the same address", p[0], p[1])
		}
	}
	distinct := [][2]string{
		{base + "/a%2Fb.mp3", base + "/a/b.mp3"},
		{base + "/a/%2F../b", base + "/b"},
		{base + "/a%3Fb", base + "/a?b"},
		{base + "/a%23b", base + "/a"},
		{base + "/a%252Fb", base + "/a%2Fb"},
		{base + "/a?x=1%262", base + "/a?x=1&2"},
		{base + "/a?", base + "/a"},
		{base + "/a", base + "/A"},
		{base + "/a", base + "/a/"},
		{base + "/a", base + ":8443/a"},
		{base + "/a", "http://example.org/a"},
	}
	// RFC 3986 section 2.2: a reserved character and its escape differ.
	for _, c := range []string{"!", "$", "&", "'", "(", ")", "*", "+", ",", ";", "=", ":", "@"} {
		distinct = append(distinct, [2]string{base + "/a" + c, base + "/a" + PublicURL("", c)[1:]})
	}
	for _, p := range distinct {
		if p[0] != p[1] && key(p[0]) == key(p[1]) {
			t.Errorf("%q and %q should be different addresses", p[0], p[1])
		}
	}
}
