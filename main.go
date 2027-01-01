// govjob-tracker watches Indian government job notification pages.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"govjob-tracker/internal/config"
	"govjob-tracker/internal/pdf"
	"govjob-tracker/internal/source"
	"govjob-tracker/internal/store"
)

const usage = `usage: govjob-tracker <command> [flags]
  sync           [--init] [--daily] [--browser] [--source name]
  list           [--unread] [--source name] [--days 7] [--limit 30] [--all] [--mark-read]
  check-sources  [--source name] [--browser] [--show 3] [--dump file]
  open <id>      [--with librewolf]
  pdf  <id|url>  [--n 2] [--browser] [--with zathura]
  scan <id|url|file.pdf> [--n 2] [--browser] [--full]
All commands accept --config path.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	cmd := args[0]
	def, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var (
		cfgPath  = fs.String("config", filepath.Join(def, "govjob-tracker", "config.yaml"), "config file")
		only     = fs.String("source", "", "limit to one source")
		category = fs.String("category", "", "limit to one category (sync, check-sources)")
		with     = fs.String("with", "", "program used to open the link or PDF")
		pick     = fs.Int("n", 0, "which PDF, when a page has several")
		full     = fs.Bool("full", false, "show every match in scan")
		browser  = fs.Bool("browser", false, "render JavaScript sites with headless chromium")
		initDB   = fs.Bool("init", false, "record current listings without alerting")
		daily    = fs.Bool("daily", false, "skip if already synced today")
		unread   = fs.Bool("unread", false, "unread only")
		days     = fs.Int("days", 0, "first seen in the last N days")
		limit    = fs.Int("limit", 30, "max rows, 0 for all")
		all      = fs.Bool("all", false, "include keyword-filtered posts")
		markRead = fs.Bool("mark-read", false, "mark shown rows as read")
		show     = fs.Int("show", 3, "sample titles per source")
		dump     = fs.String("dump", "", "save the fetched page (use with --source)")
	)
	// Accept flags before or after the id.
	var pos []string
	for rest := args[1:]; ; {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	arg := ""
	if len(pos) > 0 {
		arg = pos[0]
	}

	switch cmd {
	case "list", "open":
		db, err := store.Open()
		if err != nil {
			return err
		}
		defer db.Close()
		if cmd == "open" {
			opener := *with
			if opener == "" {
				if cfg, err := config.Load(*cfgPath); err == nil {
					opener = cfg.OpenWith
				}
			}
			return openJob(db, arg, opener)
		}
		jobs, err := db.List(store.Filter{Source: *only, Days: *days, Limit: *limit, Unread: *unread, All: *all})
		if err != nil {
			return err
		}
		printTable(jobs)
		if *markRead {
			return db.Mark("is_read", jobs)
		}
		return nil
	case "sync", "check-sources", "pdf", "scan":
	default:
		return errors.New(usage)
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	client := &source.Client{UserAgent: cfg.UserAgent, Retries: cfg.Retries, Browser: *browser,
		Driver: cfg.Driver, Binary: cfg.Binary}
	if cmd == "pdf" || cmd == "scan" {
		file, err := getPDF(ctx, cfg, client, arg, *pick)
		if err != nil {
			return err
		}
		if cmd == "pdf" {
			fmt.Println("saved:", file)
			if *with != "" {
				return exec.Command(*with, file).Start()
			}
			return nil
		}
		return scan(ctx, file, *full)
	}
	var sources []config.Source
	for _, s := range cfg.Sources {
		// check-sources with --category also tests disabled boards.
		wanted := s.Enabled || (cmd == "check-sources" && *category != "")
		if *category != "" {
			wanted = wanted && s.Category == *category
		}
		if (*only == "" && wanted) || s.Name == *only {
			sources = append(sources, s)
		}
	}
	if len(sources) == 0 {
		return errors.New("no matching enabled source")
	}
	if cmd == "check-sources" {
		client.Retries = 0
		return check(ctx, client, sources, *show, *dump)
	}

	db, err := store.Open()
	if err != nil {
		return err
	}
	defer db.Close()
	today := time.Now().Format(time.DateOnly)
	if *daily && db.LastSyncDay() == today {
		fmt.Println("already synced today")
		return nil
	}

	ok := 0
	for i, o := range fetchAll(ctx, client, sources) {
		s := sources[i]
		if o.err != nil {
			fmt.Fprintf(os.Stderr, "warn: %s: %v\n", s.Name, o.err)
			continue
		}
		match := func(title string) bool { return cfg.Matches(s, title) }
		silent, err := db.Save(s.Name, o.res.Jobs, match, *initDB)
		if err != nil {
			return err
		}
		ok++
		if silent {
			fmt.Printf("%s: seeded %d existing listings (no alert)\n", s.Name, len(o.res.Jobs))
		}
	}
	if ok == 0 {
		return errors.New("every source failed (is the network up?)")
	}

	pending, err := db.List(store.Filter{Pending: true})
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		fmt.Println("no new matching jobs")
	} else {
		printTable(pending)
		// If this fails the rows stay pending and are retried next sync.
		if err := notify(pending); err != nil {
			return fmt.Errorf("notification: %w", err)
		}
		if err := db.Mark("notified", pending); err != nil {
			return err
		}
	}
	return db.SetLastSyncDay(today)
}

type outcome struct {
	res  source.Result
	err  error
	took time.Duration
}

// fetchAll fetches concurrently; one broken site never stops the others.
func fetchAll(ctx context.Context, c *source.Client, sources []config.Source) []outcome {
	out := make([]outcome, len(sources))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8) // don't open every site at once
	for i, s := range sources {
		wg.Add(1)
		go func(i int, s config.Source) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			start := time.Now()
			defer func() {
				if r := recover(); r != nil {
					out[i].err = fmt.Errorf("adapter panic: %v", r)
				}
				out[i].took = time.Since(start)
			}()
			out[i].res, out[i].err = source.New(s, c).Fetch(ctx)
		}(i, s)
	}
	wg.Wait()
	return out
}

func check(ctx context.Context, c *source.Client, sources []config.Source, show int, dump string) error {
	for i, o := range fetchAll(ctx, c, sources) {
		state := "OK"
		if o.err != nil {
			state = "FAIL: " + o.err.Error()
		}
		fmt.Printf("%-13s http=%-3d %6dms items=%-4d %s\n", sources[i].Name, o.res.Status,
			o.took.Milliseconds(), len(o.res.Jobs), state)
		for j := 0; j < show && j < len(o.res.Jobs); j++ {
			fmt.Printf("    - %s\n      %s\n", o.res.Jobs[j].Title, o.res.Jobs[j].RawURL)
		}
		if dump != "" && len(sources) == 1 {
			if err := os.WriteFile(dump, o.res.Body, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

func printTable(jobs []store.Job) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNEW\tSOURCE\tSEEN\tTITLE")
	for _, j := range jobs {
		mark := ""
		if !j.Read {
			mark = "*"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", j.Hash[:8], mark, j.Source,
			j.FirstSeen.Format("02 Jan"), truncate(j.Title, 80))
	}
	w.Flush()
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func notify(jobs []store.Job) error {
	var lines []string
	for i, j := range jobs {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("+%d more (govjob-tracker list --unread)", len(jobs)-5))
			break
		}
		// Titles come from websites, so escape notification markup.
		lines = append(lines, html.EscapeString(fmt.Sprintf("[%s] %s", j.Source, truncate(j.Title, 70))))
	}
	return exec.Command("notify-send", "--app-name=govjob-tracker",
		fmt.Sprintf("%d new government job notice(s)", len(jobs)), strings.Join(lines, "\n")).Run()
}

func openJob(db *store.Store, id, with string) error {
	j, err := db.Find(id)
	if err != nil {
		return err
	}
	if !isWeb(j.RawURL) {
		return fmt.Errorf("refusing to open %q", j.RawURL)
	}
	if with == "" {
		with = "xdg-open" // your default browser
	}
	fmt.Println(j.RawURL)
	if err := exec.Command(with, j.RawURL).Start(); err != nil {
		return err
	}
	return db.Mark("is_read", []store.Job{j})
}

func isWeb(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// getPDF resolves a local file, a URL or a job ID to a PDF on disk.
func getPDF(ctx context.Context, cfg *config.Config, c *source.Client, arg string, pick int) (string, error) {
	if arg == "" {
		return "", errors.New("give an id, url or file.pdf")
	}
	if st, err := os.Stat(arg); err == nil && !st.IsDir() {
		return arg, nil
	}
	target, folder := arg, "manual"
	s := config.Source{Timeout: 2 * time.Minute}
	if !isWeb(arg) {
		db, err := store.Open()
		if err != nil {
			return "", err
		}
		defer db.Close()
		j, err := db.Find(arg)
		if err != nil {
			return "", err
		}
		target, folder = j.RawURL, j.Hash[:8]
		for _, src := range cfg.Sources {
			if src.Name == j.Source {
				s.CAFile, s.Render = src.CAFile, src.Render
			}
		}
	}
	dir, err := store.Dir()
	if err != nil {
		return "", err
	}
	return pdf.Fetch(ctx, c, s, target, pick, filepath.Join(dir, "pdfs", folder))
}

func scan(ctx context.Context, file string, full bool) error {
	pages, err := pdf.Pages(ctx, file)
	if err != nil {
		return err
	}
	max := 5
	if full {
		max = 1000
	}
	report := fmt.Sprintf("# Scan of %s (%d pages)\nQuoted lines only, keyword matched. Verify in the PDF.\n%s",
		filepath.Base(file), len(pages), pdf.Report(pages, max))
	fmt.Print(report)
	out := strings.TrimSuffix(file, ".pdf") + ".report.md"
	fmt.Println("\nsaved:", out, "\nPDF:  ", file)
	return os.WriteFile(out, []byte(report), 0o600)
}
