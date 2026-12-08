package canvas

import (
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// ParseBaseURL validates and normalizes a Canvas installation URL.
func ParseBaseURL(value string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme != "https" || apiHostname(u) == "" ||
		u.Opaque != "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(value, "#") {
		return nil, errBaseURL
	}
	if port := u.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return nil, errBaseURL
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path != "" && (!cleanPath(u.Path) || strings.HasSuffix(u.Path, "/api/v1")) {
		return nil, errBaseURL
	}
	u.RawPath = ""
	return u, nil
}

var errBaseURL = errors.New("CANVAS_BASE_URL must be a valid HTTPS installation URL without credentials, /api/v1, a query, or a fragment")

// SameOrigin compares HTTPS origins, including the effective port.
func SameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || a.Scheme != "https" || b.Scheme != "https" {
		return false
	}
	host := apiHostname(a)
	return host != "" && host == apiHostname(b) && httpsPort(a) == httpsPort(b)
}

// Compare the ASCII hostname net/http will send to DNS. Unicode case folding
// alone can treat two distinct IDNA names as the same origin.
func apiHostname(u *url.URL) string {
	host := u.Hostname()
	if strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return ""
		}
		host = ascii
	}
	return strings.ToLower(host)
}

func httpsPort(u *url.URL) uint64 {
	if u.Port() == "" {
		return 443
	}
	p, _ := strconv.ParseUint(u.Port(), 10, 16)
	return p
}

func cleanPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.Contains(p, "\\") &&
		path.Clean(p) == strings.TrimSuffix(p, "/")
}
