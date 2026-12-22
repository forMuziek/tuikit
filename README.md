# tui

A component framework on [Bubble Tea v2](https://github.com/charmbracelet/bubbletea), and the tools built on it.

| Path          | What                                                        |
|---------------|-------------------------------------------------------------|
| `.` (`tui`)   | The framework: node tree, focus and message routing, layout |
| `widget/`     | Reusable components: list, input, menu, bar chart, and more |
| `rss/`        | Feed fetching, scheduling and storage (SQLite)              |
| `repo/`       | Git workspaces: finding repos, config, running git          |
| `weather/`    | Latvia Open-Meteo grid, gob cache, surveyed border, towns   |
| `media/`      | Video frames through ffmpeg, paced for the terminal         |
| `plan/`       | Chore calendar, recurrence rules, DSL parser, SQLite store  |
| `host/`       | tuitui's tool catalog and settings                          |
| `cmd/tt/`     | tuitui: every tool with what it is for, and runs them       |
| `cmd/rss/`    | The RSS reader                                              |
| `cmd/gitt/`   | Multi-repo git client                                       |
| `cmd/weather/`| Radar-style weather map of Latvia with hourly forecast      |
| `cmd/plan/`   | Personal planner & chore tracker with flexible schedules    |
| `cmd/view/`   | Pictures as coloured ASCII, half blocks or Braille (for fun) |
| `cmd/demo/`   | A minimal three-pane example                                |

## Building

Needs Go 1.27.3 or newer. No C compiler: SQLite is the pure-Go `modernc.org/sqlite`.

Build into `bin/` at the repository root:

```sh
go build -o bin/ ./cmd/...
```

For Windows from Linux or WSL (add `-buildvcs=false` inside the devcontainer):

```sh
GOOS=windows GOARCH=amd64 go build -o bin/ ./cmd/...
```

`rss` keeps `rss.db` in the same folder as gitt's `gitt.yaml` (`%AppData%\tui`, `~/Library/Application Support/tui`, `~/.config/tui`) unless `-db` says otherwise.

The TUIs need a real terminal (Windows Terminal, WezTerm, any Linux terminal), not an IDE output panel.

## Tests

```sh
go test ./...
```

The app tests drive the real TUIs headless against local HTTP servers and log the rendered screens; add `-v` to see
them.

## Running tt (tuitui)

```sh
tt [-config FILE]            # the list; settings in %AppData%\tui\tt.yaml (~/.config/tui/tt.yaml)
tt TOOL [args...]            # run one tool directly
```

Enter runs the selected tool full screen and comes back to the list when it exits; `t` opens it in a tab instead;
`q` quits. `/` filters. `a` adds
another program by path, `A` a whole folder of them (read again on every start, so new programs in it show up), `e`
changes an added program, `d` removes it or stops listing its folder; Ctrl+P lists every command. The descriptions
of the tools here come from `tools.yaml`, which `go run ./tools/install` writes beside the executables; a folder
added with `A` may have its own.

In tabs, every key goes to the tool in the focused pane but Ctrl+B (`leader` in `tt.yaml`), which takes one more key:
arrows or `hjkl` focus a pane, `HJKL` swap it with its neighbour, `v` and `s` split right and down (asking which
tool), `o` turns a split, `r` resizes with the arrows until Enter, `z` zooms, `t` a new tab, `1`-`9`, `n`, `p` switch
tabs, `0` back to the list (Ctrl+B there comes back), `x` closes the pane, `S` saves the tabs as a layout, `q`
quits, Ctrl+B sends Ctrl+B. The mouse: click a tab, drag a border between panes; a click on another pane focuses it.
`L` in the list, or `tt -layout NAME`, opens a saved layout.

## Running the RSS reader

```sh
rss [-db file]               # the TUI; data in rss.db in the config folder (see Building)
rss add URL...               # add feeds by feed or site address
rss import FILE              # OPML from another reader
rss export [FILE]            # OPML out, to stdout without FILE
```

In both TUIs, Ctrl+P (or `?`) opens the command palette: every action with its key; type to filter.

## Running gitt

```sh
gitt                         # pick a workspace; esc browses the current directory
gitt DIR                     # browse DIR
gitt -w NAME                 # open a saved workspace
gitt -config FILE            # workspaces file, default %AppData%\tui\gitt.yaml (~/.config/tui/gitt.yaml)
```

Needs Git 2.48 or newer on PATH. Runs by shelling out to your local `git` CLI, so your existing config, SSH keys, and credentials are used directly (nothing is stored or sent elsewhere).

## Running weather

```sh
weather [-cache FILE]        # forecast cached in %LocalAppData%\tui\weather (~/.cache/tui/weather)
```

Hourly Open-Meteo forecast over Latvia (yesterday to two days ahead), refreshed hourly while running. Keys: `1`–`5` or
`m` switch layer (precipitation, temperature, wind, gusts, cloud), `←`/`→` or `,`/`.` step an hour, `<`/`>` step 6
hours, `[`/`]` step a day, `n` jumps to now, `space`/`p` plays `now−6h..now+24h`, `/` finds a town or coordinates, `w`
toggles wind arrows, `t` cycles town labels, `u` switches `m/s` and `km/h`, `s` toggles the side panel (legend stays
visible above the hour strip), `r` refreshes. Display preferences and selected point are remembered in `view.json`.

## Running view

```sh
view [FOLDER | FILE]         # a folder tree beside the picture; m: ASCII / blocks / Braille, c: B&W, e: outlines
```

Videos play too, with sound, when ffmpeg is on PATH: `winget install Gyan.FFmpeg` on Windows brings ffmpeg, ffprobe
and ffplay. p pauses; , and . step 5 s, < and > a minute; 0–9 jump to 0–90 %; t goes to a typed time; [ and ]
change the speed.

## Running plan

```sh
plan [-db file]              # SQLite DB in %AppData%\tui\plan.db (~/.config/tui/plan.db)
```

Default view is a sliding 8-day week ahead starting from yesterday (`yesterday..today+6`), opening focused on today.
Views: `1` Day, `2` Week (sliding), `3` Month (Monday-first grid + synced day pane), `4` All Items (distinct tasks
grouped by closest frequency — `As needed`, `Daily`, `Weekly`, `Monthly`, `Quarterly`, `Yearly`, `One-off` — plus `Birthdays` and `Holidays`, for quick lookup/editing). `←`/`→` (or `h`/`l`, `[`/`]`) step weeks or days (`[`/`]` or `<`/`>` step in Month
view too), `t` snaps back to today, `a`/`e`/`d` add/edit/delete, `space`/`x` complete early or late (or undo), `s` skip
without penalty, `/` filter, `g` toggles the XP/level/4-week heatmap panel, `ctrl+p`/`?` opens the command palette.

Schedules use a compositional visual builder (`←`/`→`, `space`, digit entry, clickable weekday/month chips) with live next-dates preview: Kind (`Chore`, `Birthday` with optional birth year, `Holiday`, `Event`), Repeat (`As needed` repeatable anytime chores like dishes/laundry showing last-done and count today, `Once` one-offs, `Days`, `Weeks`, `Months`, `Quarters`, `Years`, `Specific dates`, `Easter`), arbitrary intervals (`every 2 months on the last Saturday`, `every 2 quarters`), multi-weekday/multi-month toggles (`last Sunday of Mar, Oct`), `Nth` weekday or day-of-month (`last day`), quarter month (`1st`/`2nd`/`3rd`), Fixed vs After-completion anchor, Before-date deadline + lead window, and Effort. Latvian holidays (including computed Easter) seed automatically on a fresh DB.
