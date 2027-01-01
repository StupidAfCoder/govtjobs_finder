# govjob-tracker

## Setup
Needs Go 1.22+, gcc (for SQLite), `notify-send` (libnotify), `xdg-open`, `pdftotext` (poppler-utils).
For JavaScript sites: geckodriver (LibreWolf/Firefox) or chromedriver (Chromium/Brave).

    make install
    govjob-tracker check-sources --browser   # see what works
    govjob-tracker sync --init --browser     # record current posts silently
    make timer                               # run daily

Make sure `~/.local/bin` is on your PATH.

## How it works
Boot/login -> timer -> `sync --daily` -> fetch all sources in parallel -> apply filters ->
insert unseen posts into `~/.local/share/govjob-tracker/jobs.db` -> one desktop notification.

- A source's first successful fetch is always silent, so a site that was down during setup won't flood you later.
- If a notification fails, those posts stay pending for the next sync.
- `--daily` skips the run if one already succeeded today. A source that failed in that run waits until tomorrow.

## Daily use
    govjob-tracker list --unread
    govjob-tracker list --source isro --days 7 --mark-read
    govjob-tracker list --all            # includes filtered-out posts
    govjob-tracker open 3fa9             # ID prefix from list
    govjob-tracker sync                  # check right now

## PDFs
    govjob-tracker pdf 3fa9              # download; lists choices if the page has several
    govjob-tracker pdf 3fa9 --n 2
    govjob-tracker scan 3fa9 [--full]    # dates, eligibility, fee, documents... with page numbers
    govjob-tracker scan ~/Downloads/advt.pdf

PDFs and reports are kept under `~/.local/share/govjob-tracker/pdfs/`.
The scan quotes lines by keyword. It can miss or mis-group things (especially tables and Hindi text)
and it does not judge whether a notice is irregular. Read the cited pages before you act.

## Browsers
`open` uses your default browser, or `open_with` / `--with`.
Rendering uses WebDriver: set `webdriver` and `browser_binary` if auto-detect fails.
Flatpak browsers are sandboxed and usually will not work with a host driver.

## Categories
    govjob-tracker check-sources --category state --browser   # includes disabled boards
    govjob-tracker sync --category banking

## Choosing job types (~/.config/govjob-tracker/config.yaml)
- `keywords`: a post alerts if any regex matches. Add `'\bIT\b'`, `'apprentice'`, `'intern'`, `'JRF'`.
- `exclude`: drops matching posts, and wins over keywords.
- `track_all: true`: everything from that board, ignoring both lists.
- `enabled: false`: turns a board off.

Filtering happens when a post is first seen. New filters don't re-alert old posts; use `list --all`.

## Fixing a broken source
1. `govjob-tracker check-sources --source isro --dump /tmp/isro.html`
   (add `--browser` for UPSC). The dump is exactly what the scraper received.
2. Open the live page, press F12, pick the element picker (Ctrl+Shift+C) and click a job title.
3. Find the element that repeats once per job (a `tr`, `li` or card div). That is `item`.
   Title, link and date selectors are relative to it.
4. Test in the Console: `document.querySelectorAll("table tr").length`
   should be close to the number of jobs. Then edit the YAML and rerun check-sources.
5. Nav links slipping in: add their container to `strip`, or tighten `include` / `link_match`.

**Empty dump but jobs visible in the browser?** The page uses JavaScript. In F12 -> Network ->
Fetch/XHR, reload and find the request returning the job list. If there is one, use
`type: json`, set `url` to it, and set `items_path`, `title_key`, `date_key` from its Response tab.
Otherwise set `render: true`.

**TLS certificate errors:** usually the site omits its intermediate certificate. Check with
`openssl s_client -connect HOST:443 -servername HOST -showcerts`. In the browser, click the padlock,
view the certificate, download the intermediate as PEM and set `ca_file: /full/path.pem`.
Do not disable verification: you would be trusting PDF links from anyone in the middle.

## Cron instead of systemd
    @reboot   sleep 60 && DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus $HOME/.local/bin/govjob-tracker sync --daily
    0 * * * * DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus $HOME/.local/bin/govjob-tracker sync --daily

Replace 1000 with `id -u`. For `--browser` under cron, set `browser_cmd` to chromium's full path.

## Logs
    systemctl --user list-timers govjob-tracker.timer
    journalctl --user -u govjob-tracker -n 50
