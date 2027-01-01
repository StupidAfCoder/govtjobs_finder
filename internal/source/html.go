package source

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"govjob-tracker/internal/config"
)

const defaultStrip = "script, style, noscript, nav, header, footer, [role=navigation], .breadcrumb, .pager, .pagination"

var genericText = regexp.MustCompile(`(?i)^(home|read more|view( more| all)?|click here|download|get details|more( details| info)?|next|previous|archives?|skip to .*)$`)

var onclickURL = regexp.MustCompile(`location(?:\.href)?\s*=\s*['"]([^'"]+)['"]`)

type htmlAdapter struct {
	s config.Source
	c *Client
}

func (a *htmlAdapter) Fetch(ctx context.Context) (Result, error) {
	body, status, err := a.c.Get(ctx, a.s)
	res := Result{Status: status, Body: body}
	if err == nil {
		res.Jobs, err = ParseHTML(a.s, body)
	}
	if err == nil && len(res.Jobs) == 0 {
		hint := "check item/include selectors"
		if a.s.Render && !a.c.Browser {
			hint = "JavaScript site, retry with --browser"
		}
		err = fmt.Errorf("0 items (%s)", hint)
	}
	return res, err
}

// ParseHTML applies the configured selectors to a page.
func ParseHTML(s config.Source, body []byte) ([]JobListing, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	doc.Find(defaultStrip).Remove()
	if s.Strip != "" {
		doc.Find(s.Strip).Remove()
	}
	include := regexp.MustCompile(s.Include) // validated by config.Load
	linkMatch := regexp.MustCompile(s.LinkMatch)

	var jobs []JobListing
	seen := map[string]bool{}
	doc.Find(s.Item).Each(func(_ int, item *goquery.Selection) {
		link := item
		if !item.Is("a[href]") {
			sel := s.Link
			if sel == "" {
				sel = "a[href]"
			}
			link = item.Find(sel).First()
		}
		href, _ := link.Attr("href")
		if href == "" { // some sites (ISRO) use <button onclick="location.href='x'">
			btn := item.Find("[onclick]").First()
			if m := onclickURL.FindStringSubmatch(btn.AttrOr("onclick", "")); m != nil {
				href = m[1]
			}
		}
		abs := resolve(s.BaseURL, href)
		if abs == "" || !linkMatch.MatchString(abs) {
			return
		}

		var parts []string
		for _, sel := range strings.Split(s.Title, "|") {
			if sel = strings.TrimSpace(sel); sel != "" {
				if t := clean(item.Find(sel).First().Text()); t != "" {
					parts = append(parts, t)
				}
			}
		}
		title := strings.Join(parts, " - ")
		if title == "" {
			title = clean(link.Text())
		}
		if title == "" || genericText.MatchString(title) {
			title = clean(link.AttrOr("title", item.Text()))
		}
		if len([]rune(title)) < 10 || genericText.MatchString(title) || !include.MatchString(title+" "+abs) {
			return
		}
		if r := []rune(title); len(r) > 300 {
			title = string(r[:300])
		}
		key := Normalize(abs) + "|" + title
		if seen[key] {
			return
		}
		seen[key] = true

		date := ""
		if s.Date != "" {
			date = clean(item.Find(s.Date).First().Text())
		}
		jobs = append(jobs, JobListing{s.Name, title, Normalize(abs), abs, date, s.Category})
	})
	return jobs, nil
}
