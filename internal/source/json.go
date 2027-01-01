package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"govjob-tracker/internal/config"
)

type jsonAdapter struct {
	s config.Source
	c *Client
}

func (a *jsonAdapter) Fetch(ctx context.Context) (Result, error) {
	body, status, err := a.c.Get(ctx, a.s)
	res := Result{Status: status, Body: body}
	if err == nil {
		res.Jobs, err = ParseJSON(a.s, body)
	}
	return res, err
}

// ParseJSON reads listings from an XHR/JSON endpoint.
func ParseJSON(s config.Source, body []byte) ([]JobListing, error) {
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	items, ok := walk(root, s.ItemsPath).([]any)
	if !ok || len(items) == 0 {
		return nil, fmt.Errorf("no array at items_path %q", s.ItemsPath)
	}
	var jobs []JobListing
	for _, it := range items {
		title := clean(text(walk(it, s.TitleKey)))
		if title == "" {
			continue
		}
		var link string
		if p := findPDF(it); p != "" {
			p = strings.TrimPrefix(strings.ReplaceAll(p, `\`, "/"), "/")
			base := s.FileBase
			if base == "" {
				base = s.BaseURL
			}
			link = resolve(base, p)
		}
		if link == "" { // no attachment: link to the board, unique per record
			id := text(walk(it, "id"))
			link = s.BaseURL
			if id != "" {
				link += "?id=" + url.QueryEscape(id)
			}
		}
		date := text(walk(it, s.DateKey))
		if len(date) > 10 {
			date = date[:10]
		}
		jobs = append(jobs, JobListing{s.Name, title, Normalize(link), link, date, s.Category})
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("no item has title_key %q", s.TitleKey)
	}
	return jobs, nil
}

func walk(v any, path string) any {
	if path == "" {
		return v
	}
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

// findPDF returns the first string anywhere in v that ends in ".pdf".
func findPDF(v any) string {
	switch t := v.(type) {
	case string:
		if strings.HasSuffix(strings.ToLower(t), ".pdf") && strings.ContainsAny(t, `/\`) {
			return t
		}
	case map[string]any:
		for _, k := range []string{"path", "url", "redirectUrl", "attachments"} {
			if p := findPDF(t[k]); p != "" {
				return p
			}
		}
	case []any:
		for _, x := range t {
			if p := findPDF(x); p != "" {
				return p
			}
		}
	}
	return ""
}
