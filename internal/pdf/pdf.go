// Package pdf downloads notification PDFs and extracts cited facts from them.
package pdf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"govjob-tracker/internal/config"
	"govjob-tracker/internal/source"
)

type Link struct{ Text, URL string }

func IsPDF(b []byte) bool { return bytes.HasPrefix(b, []byte("%PDF-")) }

var wanted = regexp.MustCompile(`(?i)(\.pdf|/file/|download|advertisement|notification)`)

// Links returns the likely PDF links on an HTML notice page.
func Links(page []byte, base string) ([]Link, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(page))
	if err != nil {
		return nil, err
	}
	b, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	var out []Link
	seen := map[string]bool{}
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		ref, err := url.Parse(strings.TrimSpace(a.AttrOr("href", "")))
		if err != nil {
			return
		}
		u := b.ResolveReference(ref)
		text := printable(strings.Join(strings.Fields(a.Text()), " "))
		if (u.Scheme != "http" && u.Scheme != "https") || seen[u.String()] ||
			!wanted.MatchString(u.Path+" "+text) {
			return
		}
		seen[u.String()] = true
		out = append(out, Link{text, u.String()})
	})
	return out, nil
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Fetch saves the PDF behind target into dir. If target is a page with several
// PDFs, pick (1-based) chooses one.
func Fetch(ctx context.Context, c *source.Client, s config.Source, target string, pick int, dir string) (string, error) {
	s.URL = target
	body, _, err := c.Get(ctx, s)
	if err != nil {
		return "", err
	}
	if !IsPDF(body) {
		links, err := Links(body, target)
		if err != nil {
			return "", err
		}
		if len(links) == 0 {
			return "", fmt.Errorf("no PDF link on %s (try --browser, or download it yourself and run: scan file.pdf)", target)
		}
		if len(links) == 1 {
			pick = 1
		}
		if pick < 1 || pick > len(links) {
			for i, l := range links {
				fmt.Printf("%3d. %s\n     %s\n", i+1, l.Text, l.URL)
			}
			return "", fmt.Errorf("several candidates, choose one with --n")
		}
		s.URL, s.Render = links[pick-1].URL, false
		if body, _, err = c.Get(ctx, s); err != nil {
			return "", err
		}
		if !IsPDF(body) {
			return "", fmt.Errorf("%s is not a PDF", s.URL)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "notice"
	if u, err := url.Parse(s.URL); err == nil {
		name = strings.TrimSuffix(unsafe.ReplaceAllString(path.Base(u.Path), "_"), ".pdf")
	}
	if len(name) > 60 {
		name = name[:60]
	}
	// The content hash is in the name, so a silently replaced file is kept
	// beside the old one instead of overwriting it.
	sum := fmt.Sprintf("%x", sha256.Sum256(body))
	file := filepath.Join(dir, name+"-"+sum[:12]+".pdf")
	if old, _ := filepath.Glob(filepath.Join(dir, name+"-*.pdf")); len(old) > 0 {
		if _, err := os.Stat(file); err != nil {
			fmt.Printf("WARNING: this file changed since your last download. Older copy: %s\n", old[0])
		}
	}
	return file, os.WriteFile(file, body, 0o600)
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// Pages extracts text per page using poppler's pdftotext.
func Pages(ctx context.Context, file string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", file, "-").Output()
	if err != nil {
		return nil, fmt.Errorf("pdftotext (install poppler-utils): %w", err)
	}
	if len(strings.TrimSpace(string(out))) < 200 {
		return nil, fmt.Errorf("almost no text: probably a scanned PDF. Run: ocrmypdf %q ocr.pdf, then scan ocr.pdf", file)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\f"), "\f"), nil
}

var topics = []struct {
	name string
	re   *regexp.Regexp
}{
	{"Important dates", regexp.MustCompile(`(?i)(last date|closing date|opening date|important dates|date of (the )?(exam|test)|commencement)`)},
	{"Vacancies", regexp.MustCompile(`(?i)(vacanc|no\. of posts|number of posts)`)},
	{"Qualification / eligibility", regexp.MustCompile(`(?i)(essential qualification|educational qualification|eligib|B\.?Tech|\bB\.E\b|degree in)`)},
	{"Age limit", regexp.MustCompile(`(?i)(age limit|upper age|age relaxation|years of age)`)},
	{"Fee", regexp.MustCompile(`(?i)(application fee|examination fee|intimation charge|fee of)`)},
	{"Selection process", regexp.MustCompile(`(?i)(selection (process|procedure)|scheme of (the )?exam|interview|written (test|exam)|GATE score)`)},
	{"How to apply", regexp.MustCompile(`(?i)(how to apply|apply online|mode of application|applications? (must|should) be)`)},
	{"Documents", regexp.MustCompile(`(?i)(documents? (required|to be)|certificates?|photograph|signature|enclos|self.attested)`)},
	{"Pay", regexp.MustCompile(`(?i)(pay (scale|level|matrix|band)|stipend|emoluments|\bCTC\b|basic pay)`)},
	{"Rejection / bond / conditions", regexp.MustCompile(`(?i)(rejected|disqualif|debarr|service bond|surety|cancel)`)},
}

var dateRe = regexp.MustCompile(`(?i)\b(\d{1,2}[./-]\d{1,2}[./-]\d{2,4}|\d{1,2}(st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*,?\s+\d{4})\b`)

// Report quotes matching lines with page numbers. It never paraphrases, so
// every statement can be checked against the PDF. max is hits per topic.
func Report(pages []string, max int) string {
	var b strings.Builder
	for _, t := range topics {
		fmt.Fprintf(&b, "\n## %s\n", t.name)
		hits := 0
		for p, page := range pages {
			lines := nonEmpty(page)
			for i := 0; i < len(lines) && hits < max; i++ {
				if !t.re.MatchString(lines[i]) {
					continue
				}
				end := min(i+3, len(lines))
				fmt.Fprintf(&b, "- [p.%d] %s\n", p+1, strings.Join(lines[i:end], " / "))
				hits++
				i = end - 1
			}
		}
		if hits == 0 {
			b.WriteString("- not found by keyword, check the PDF\n")
		}
	}
	var closing []string
	seen := map[string]bool{}
	for p, page := range pages {
		for _, l := range nonEmpty(page) {
			low := strings.ToLower(l)
			if !strings.Contains(low, "last date") && !strings.Contains(low, "closing date") {
				continue
			}
			for _, d := range dateRe.FindAllString(l, -1) {
				if !seen[d] {
					seen[d] = true
					closing = append(closing, fmt.Sprintf("%s (p.%d)", d, p+1))
				}
			}
		}
	}
	if len(closing) > 1 {
		fmt.Fprintf(&b, "\n## Check this\nMore than one date on 'last date' lines (may be fee, hard copy or remote areas): %s\n", strings.Join(closing, ", "))
	}
	return b.String()
}

func nonEmpty(page string) []string {
	var out []string
	for _, l := range strings.Split(page, "\n") {
		if l = strings.Join(strings.Fields(printable(strings.ReplaceAll(l, "\t", " "))), " "); l != "" {
			out = append(out, l)
		}
	}
	return out
}
