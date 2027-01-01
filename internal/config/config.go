// Package config loads and validates config.yaml.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

type Config struct {
	UserAgent string        `yaml:"user_agent"`
	Timeout   time.Duration `yaml:"timeout"`
	Retries   int           `yaml:"retries"`
	Driver    string        `yaml:"webdriver"`
	Binary    string        `yaml:"browser_binary"`
	OpenWith  string        `yaml:"open_with"`
	Include   string        `yaml:"default_include"`
	Keywords  []string      `yaml:"keywords"`
	Exclude   []string      `yaml:"exclude"`
	Sources   []Source      `yaml:"sources"`

	keywords, exclude []*regexp.Regexp
}

type Source struct {
	Name     string        `yaml:"name"`
	Enabled  bool          `yaml:"enabled"`
	Type     string        `yaml:"type"` // html (default) or json
	URL      string        `yaml:"url"`
	BaseURL  string        `yaml:"base_url"`
	Category string        `yaml:"category"`
	TrackAll bool          `yaml:"track_all"`
	Timeout  time.Duration `yaml:"timeout"`
	Render   bool          `yaml:"render"` // needs --browser (JavaScript site)
	CAFile   string        `yaml:"ca_file"`

	// HTML selectors. Title and Date are relative to Item.
	Strip     string `yaml:"strip"`
	Item      string `yaml:"item"`
	Title     string `yaml:"title"` // "a | b" joins both
	Link      string `yaml:"link"`
	Date      string `yaml:"date"`
	Include   string `yaml:"include"` // regex on "title url"
	LinkMatch string `yaml:"link_match"`

	// JSON paths, dot separated.
	ItemsPath string `yaml:"items_path"`
	TitleKey  string `yaml:"title_key"`
	DateKey   string `yaml:"date_key"`
	FileBase  string `yaml:"file_base"`
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	c := &Config{Timeout: 25 * time.Second, Retries: 2, Include: `(?i)(recruit|advertis|advt|vacanc|notification|apprentice|engagement|walk.?in|\.pdf)`}
	if err := yaml.UnmarshalWithOptions(raw, c, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if c.keywords, err = compile(c.Keywords); err != nil {
		return nil, err
	}
	if c.exclude, err = compile(c.Exclude); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range c.Sources {
		s := &c.Sources[i]
		if s.Name == "" || s.URL == "" || seen[s.Name] {
			return nil, fmt.Errorf("source #%d: needs a unique name and a url", i+1)
		}
		seen[s.Name] = true
		if s.Type == "" {
			s.Type = "html"
		}
		if s.Type != "html" && s.Type != "json" {
			return nil, fmt.Errorf("%s: unknown type %q", s.Name, s.Type)
		}
		if s.Type == "html" && s.Item == "" { // generic link scan
			s.Item = "a[href]"
			if s.Include == "" && s.LinkMatch == "" {
				s.Include = c.Include
			}
		}
		for _, re := range []string{s.Include, s.LinkMatch} {
			if _, err := regexp.Compile(re); err != nil {
				return nil, fmt.Errorf("%s: %w", s.Name, err)
			}
		}
		if s.Timeout == 0 {
			s.Timeout = c.Timeout
		}
		if s.BaseURL == "" {
			s.BaseURL = s.URL
		}
	}
	return c, nil
}

func compile(list []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, p := range list {
		if strings.TrimSpace(p) == "" {
			continue
		}
		re, err := regexp.Compile("(?i)" + p)
		if err != nil {
			return nil, fmt.Errorf("bad regex %q: %w", p, err)
		}
		out = append(out, re)
	}
	return out, nil
}

// Matches reports whether a title from s should be shown and alerted.
func (c *Config) Matches(s Source, title string) bool {
	if s.TrackAll {
		return true
	}
	for _, re := range c.exclude {
		if re.MatchString(title) {
			return false
		}
	}
	for _, re := range c.keywords {
		if re.MatchString(title) {
			return true
		}
	}
	return len(c.keywords) == 0
}
