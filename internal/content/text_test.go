package content_test

import (
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

func TestIsWebURL(t *testing.T) {
	t.Parallel()
	for want, values := range map[bool][]string{
		true: {
			"https://site.example.org",
			"HTTP://Old.Example.net/?p=12&x=%7e",
			"https://site.example.org?p=1",
			"https://site.example.org#1",
			"https://site.example.org:8443/a",
			"https://site.example.org:/a", // an empty port is valid
			"https://site.example.org./a",
			"https://user@site.example.org/a",
			"https://old_site.example.org/a",
			"http://localhost/a",
			"http://192.0.2.1/a",
			"http://[2001:db8::1]:8080/a",
			"https://подкаст.example.org/a",
			"https://xn--80a.example.org/a",
			// Only the host matters: these paths cannot be corrected any more.
			"http://old.example.net/100%",
			"http://old.example.net/a b/%zz?q=<x>|\"y\"",
			"http://old.example.net//a\\b/../c",
			"http://old.example.net/выпуск 1",
			"http://old.example.net/?next=https://",
			"http://old.example.net/?p=1 ",
		},
		false: {
			"",
			"episode 4",
			"urn:example:1",
			"ftp://site.example.org/a",
			"//site.example.org/a",
			"https:site.example.org/a",
			"https:/site.example.org/a",
			" https://site.example.org/a",
			"https://",
			"https:///episode",
			"https://?p=1",
			"https://#fragment",
			"https://:443/a",
			"https://user@/a",
			"https://user@:80",
			"https://./a",
			"https://../a",
			"https://.example.org/a",
			"https://-/a",
			"https://_.example.org/a",
			"https://ex%61mple.org/a", // only other characters may be encoded in a host
			"https://site..example.org/a",
			"https://site.example.org:port/a",
			"https://site.example.org:-1/a",
			"https://site.example.org:65536/a",
			"https://site.example.org:80:80/a",
			"https://site example.org/a",
			"https://site.example.org\\a",
			"https://site.example.org%/a",
			"https://site.example.org%20/a",
			"https://<site>/a",
			"https://site,example/a",
			"https://[2001:db8::1/a",
			"https://[]/a",
			"https://[site.example.org]/a",
			"https://[192.0.2.1]/a",
			"https://2001:db8::1/a",
		},
	} {
		for _, value := range values {
			if got := (&content.GUID{Value: value}).IsWebURL(); got != want {
				t.Errorf("IsWebURL(%q) = %t", value, got)
			}
		}
	}
}
