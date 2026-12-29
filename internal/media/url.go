package media

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// PublicURL appends a raw path to a base URL and percent-encodes it once.
//
// A literal plus becomes %2B because S3-compatible services may decode a bare
// plus in a URL path as a space.
func PublicURL(base, rawPath string) string {
	segments := strings.Split(rawPath, "/")
	for i, s := range segments {
		segments[i] = strings.ReplaceAll(url.PathEscape(s), "+", "%2B")
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.Join(segments, "/")
}

// SameURLKey returns a value that is equal for URLs which address the same
// resource according to RFC 3986 section 6.2: letter case of the scheme, the
// host and percent-encodings, a default port, escaped unreserved characters,
// dot segments and a fragment make no difference. An escaped reserved character
// differs from the literal one. The value may contain sensitive parts of the
// URL and must not be shown.
func SameURLKey(raw string) (string, error) {
	// Escapes come first, because %2E is a dot in a dot segment.
	u, err := url.Parse(escapePattern.ReplaceAllStringFunc(raw, normalizeEscape))
	if err != nil {
		return "", errors.New("is not a valid URL")
	}
	u = u.ResolveReference(u) // removes dot segments
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[u.Scheme] {
		host += ":" + port
	}
	key := u.Scheme + "://" + host + "/" + strings.TrimPrefix(u.EscapedPath(), "/")
	if u.RawQuery != "" || u.ForceQuery {
		key += "?" + u.RawQuery
	}
	return key, nil
}

var escapePattern = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// normalizeEscape decodes an escaped unreserved character (RFC 3986 section
// 2.3) and writes any other escape with upper-case digits.
func normalizeEscape(escape string) string {
	n, _ := strconv.ParseUint(escape[1:], 16, 8) // two hexadecimal digits
	switch c := byte(n); {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte("-._~", c) >= 0:
		return string(rune(c))
	}
	return strings.ToUpper(escape)
}

// The checks below never repeat the offending value, because a rejected URL may
// contain credentials.

// CheckSiteBase validates the base URL of the site. Feeds and the inventory
// need complete addresses, so a relative base is not enough.
func CheckSiteBase(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("is not a valid URL")
	case hasQueryOrFragment(raw):
		return errors.New("must not contain a query or a fragment")
	case u.Scheme != "http" && u.Scheme != "https", u.Hostname() == "":
		return errors.New("must be an absolute http or https URL")
	case u.User != nil:
		return errors.New("must not contain a user name or password")
	}
	return nil
}

// CheckPublicBase validates the public HTTPS base URL of an S3 bucket.
func CheckPublicBase(raw string) error {
	if raw == "" {
		return errors.New("a public base URL is required for assets in s3 mode")
	}
	u, err := parseURL(raw)
	switch {
	case err != nil:
		return err
	case u.Scheme != "https":
		return errors.New("must use https")
	case hasQueryOrFragment(raw):
		return errors.New("must not contain a query or a fragment")
	case strings.HasSuffix(strings.ToLower(u.Hostname()), ".r2.cloudflarestorage.com"):
		return errors.New("is an R2 API endpoint, not a public address; use the bucket's custom domain")
	}
	return nil
}

func hasQueryOrFragment(raw string) bool { return strings.ContainsAny(raw, "?#") }

// CheckLink validates an absolute HTTP(S) URL that is published as written.
func CheckLink(raw string) error {
	u, err := parseURL(raw)
	if err != nil {
		return err
	}
	return checkUnsigned(u)
}

// checkUnsigned splits the query itself, because url.ParseQuery drops a pair with
// a semicolon, such as one after "&amp;", or with a broken escape.
func checkUnsigned(u *url.URL) error {
	for _, pair := range strings.FieldsFunc(u.RawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		if signingParameters[strings.ToLower(name)] {
			return errors.New("looks like a signed or credentialed URL, which must not be published")
		}
	}
	return nil
}

// CheckReference validates an address inside a file that is published unchanged.
// Other programs write such files, so characters that are not percent-encoded and
// schemes such as mailto are accepted, but none that would run or show contents of
// its own, and no secrets.
func CheckReference(raw string) error {
	if strings.TrimSpace(raw) != raw {
		return errors.New("must not start or end with a space, a line break or other white space")
	}
	// url.Parse accepts a broken escape in a query and in an address like mailto:.
	broken := strings.Count(raw, "%") != len(escapePattern.FindAllStringIndex(raw, -1))
	brokenEscape := errors.New("has a % that does not start a valid escape; write a percent sign as %25")
	u, err := url.Parse(raw)
	switch {
	case err != nil && broken:
		return brokenEscape
	case err != nil:
		return errors.New("is not a valid URL")
	case !u.IsAbs() || (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == "":
		return errors.New("must be an absolute URL")
	case u.Scheme == "javascript" || u.Scheme == "vbscript" || u.Scheme == "data" || u.Scheme == "file":
		return errors.New("has a scheme that is not allowed here; use the address of a page or picture")
	case u.User != nil:
		return errors.New("must not contain a user name or password")
	}
	// A signed address is reported as such, even if it also has a broken escape.
	if err := checkUnsigned(u); err != nil || !broken {
		return err
	}
	return brokenEscape
}

// IsHTTPS reports whether an absolute URL uses HTTPS.
func IsHTTPS(raw string) bool {
	scheme, _, _ := strings.Cut(raw, ":")
	return strings.EqualFold(scheme, "https")
}

var signingParameters = map[string]bool{
	"x-amz-signature":      true,
	"x-amz-credential":     true,
	"x-amz-security-token": true,
	"awsaccesskeyid":       true,
	"signature":            true,
	"x-goog-signature":     true,
	"x-goog-credential":    true,
	"sig":                  true,
}

var uriPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:.`)

// CheckURI validates an identifier that need not be a web address.
func CheckURI(raw string) error {
	if scheme, _, _ := strings.Cut(strings.ToLower(raw), ":"); scheme == "http" || scheme == "https" {
		return CheckLink(raw)
	}
	if err := checkEncoded(raw); err != nil {
		return err
	}
	if !uriPattern.MatchString(raw) {
		return errors.New("must be an absolute URI that starts with a scheme")
	}
	return nil
}

func checkEncoded(raw string) error {
	for i := range len(raw) {
		if c := raw[i]; c <= ' ' || c >= 0x7F || strings.IndexByte("\"<>\\^`{|}", c) >= 0 {
			return errors.New("must already be percent-encoded: it contains a space, a non-ASCII character or another character that is not allowed in a URL")
		}
	}
	return nil
}

func parseURL(raw string) (*url.URL, error) {
	if err := checkEncoded(raw); err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, errors.New("is not a valid URL")
	case u.Scheme != "http" && u.Scheme != "https", u.Hostname() == "":
		return nil, errors.New("must be an absolute http or https URL")
	case u.User != nil:
		return nil, errors.New("must not contain a user name or password")
	}
	return u, nil
}
