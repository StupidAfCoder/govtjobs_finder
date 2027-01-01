// Package source contains the scraper adapters.
package source

import (
	"context"
	"net/url"
	"strings"
	"unicode"

	"govjob-tracker/internal/config"
)

type JobListing struct {
	Source, Title, URL, RawURL, PublishedDate, Category string
}

// Result carries diagnostics used by check-sources.
type Result struct {
	Jobs   []JobListing
	Status int
	Body   []byte
}

// Adapter is the pluggable interface every source implements.
type Adapter interface {
	Fetch(ctx context.Context) (Result, error)
}

// New picks an adapter. Add a case here for a site that needs custom code.
func New(s config.Source, c *Client) Adapter {
	if s.Type == "json" {
		return &jsonAdapter{s, c}
	}
	return &htmlAdapter{s, c}
}

// clean collapses whitespace and drops control characters, so web text
// cannot inject terminal escape codes.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// resolve makes href absolute and returns "" for non-web links.
func resolve(base, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	r, err := url.Parse(href)
	if err != nil {
		return ""
	}
	u := b.ResolveReference(r)
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

// Normalize removes differences that should not count as a new posting.
func Normalize(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme, u.Fragment = "https", ""
	u.Host = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(k, "utm_") {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return strings.TrimSuffix(u.String(), "/")
}
