// Command market is a watchlist of stocks, funds, gold and coins from Yahoo
// Finance: the day's price and change per symbol, and a chart of the
// selected one over a choice of ranges.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"go.yaml.in/yaml/v3"
	"tui"
	"tui/market"
	"tui/widget"
)

var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
	up    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	down  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

// Config is market.yaml in the user config folder, beside gitt.yaml.
type Config struct {
	// Currency the prices are shown in; empty shows each in its own.
	Currency string   `yaml:"currency"`
	Symbols  []string `yaml:"symbols"`
	Range    string   `yaml:"range"` // the chart's, as last chosen
	Chart    string   `yaml:"chart"` // its form: line, candles or gains
	// Refresh is how often prices are asked for again ("5m", "30s"); a
	// longer range's own Fresh wins when longer.
	Refresh string `yaml:"refresh"`
}

const (
	defaultRefresh = 5 * time.Minute
	minRefresh     = 30 * time.Second
)

// every is Refresh read, the default when unset or not a duration, never
// below the least.
func (c Config) every() time.Duration {
	d, err := time.ParseDuration(c.Refresh)
	if err != nil || c.Refresh == "" {
		return defaultRefresh
	}
	return max(d, minRefresh)
}

func loadConfig(path string) (Config, error) {
	c := Config{Currency: "EUR", Range: market.Day.Name}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c Config) save(path string) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type (
	quoteMsg struct {
		symbol string
		rng    market.Range
		q      market.Quote
		err    error
		at     time.Time
	}
	searchMsg struct {
		text  string
		found []market.Found
		err   error
	}
	tickMsg struct{}
	spinMsg struct{}
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spin() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

// key names a symbol's chart over a range in the maps below.
func key(symbol string, r market.Range) string { return symbol + "|" + r.Name }

// pair is the Yahoo symbol of the rate from one currency to another.
func pair(from, to string) string { return from + to + "=X" }

type Shell struct {
	cfg     Config
	cfgPath string
	client  *market.Client
	cache   market.Cache
	now     func() time.Time
	// quotes holds every chart read, the day's ones being the list's, and
	// currency pairs among them. at is when each was read, tried when last
	// asked for (a failure too, so one does not ask again at once).
	quotes   map[string]market.Quote
	at       map[string]time.Time
	tried    map[string]time.Time
	errs     map[string]error
	inflight map[string]bool
	// moving is move mode: arrows move the selected symbol within its
	// group; before is the order esc puts back.
	moving   bool
	before   []string
	slots    chan struct{} // at most this many requests at once
	frame    int           // the spinner's, turning while anything is asked for
	spinning bool
	rng      int // the chart's, into market.Ranges
	mode     int // the chart's: price, candles or gains
	list     *WatchList
	info     *Info
	chart    *Chart
	bar      *widget.StatusBar
	menu     *widget.Menu
	menuBox  *tui.Node
	popup    *widget.PopupMenu
	last     string // the pane focused last, for the palette to go back to
}

func (s *Shell) Render(*tui.Ctx, int, int) string { return "" }

func (s *Shell) Init() tea.Cmd {
	for _, sym := range s.cfg.Symbols {
		s.fromCache(sym, market.Day)
	}
	for _, cur := range s.currencies() {
		s.fromCache(pair(cur, s.cfg.Currency), market.Day)
	}
	s.rebuild()
	return tea.Batch(s.refresh(false), s.loadChart(), tick())
}

func tick() tea.Cmd { return tea.Tick(30*time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (s *Shell) fromCache(symbol string, r market.Range) {
	if q, at, ok := s.cache.Load(symbol, r); ok {
		s.quotes[key(symbol, r)], s.at[key(symbol, r)] = q, at
	}
}

// stale says a chart is missing or older than its range's Fresh, and was
// not asked for within that time either.
func (s *Shell) stale(symbol string, r market.Range) bool {
	k := key(symbol, r)
	last := s.at[k]
	if t := s.tried[k]; t.After(last) {
		last = t
	}
	return s.now().Sub(last) >= max(r.Fresh, s.cfg.every())
}

// fetch asks Yahoo for a chart, unless it is already being asked for.
func (s *Shell) fetch(symbol string, r market.Range) tea.Cmd {
	k := key(symbol, r)
	if s.inflight[k] {
		return nil
	}
	s.inflight[k] = true
	s.tried[k] = s.now()
	client, cache, slots, now := s.client, s.cache, s.slots, s.now
	var turn tea.Cmd
	if !s.spinning {
		s.spinning, turn = true, spin()
	}
	return tea.Batch(turn, func() tea.Msg {
		slots <- struct{}{}
		defer func() { <-slots }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		q, err := client.Chart(ctx, symbol, r)
		at := now()
		if err == nil {
			cache.Save(symbol, r, q, at)
		}
		return quoteMsg{symbol, r, q, err, at}
	})
}

// refresh asks for every day chart and rate that is stale, or all of them.
func (s *Shell) refresh(all bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, sym := range s.cfg.Symbols {
		if all || s.stale(sym, market.Day) {
			cmds = append(cmds, s.fetch(sym, market.Day))
		}
	}
	for _, cur := range s.currencies() {
		if p := pair(cur, s.cfg.Currency); all || s.stale(p, market.Day) {
			cmds = append(cmds, s.fetch(p, market.Day))
		}
	}
	if all {
		if sym, ok := s.selected(); ok && s.chartRange() != market.Day {
			cmds = append(cmds, s.fetch(sym, s.chartRange()))
		}
	}
	return tea.Batch(cmds...)
}

// currencies are those of the listed symbols other than the one shown.
func (s *Shell) currencies() []string {
	var out []string
	for _, sym := range s.cfg.Symbols {
		c := s.quotes[key(sym, market.Day)].Currency
		if c != "" && s.cfg.Currency != "" && c != s.cfg.Currency && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// rate turns an amount in cur into the shown currency; false when the rate
// is not known yet, or none is shown.
func (s *Shell) rate(cur string) (float64, bool) {
	if s.cfg.Currency == "" || cur == s.cfg.Currency {
		return 1, true
	}
	q, ok := s.quotes[key(pair(cur, s.cfg.Currency), market.Day)]
	return q.Price, ok && q.Price > 0
}

// shown is an amount in cur as the list shows it: converted when it can
// be, else in its own currency, named.
func (s *Shell) shown(v float64, cur string) (float64, string) {
	if r, ok := s.rate(cur); ok {
		if s.cfg.Currency == "" {
			return v, cur
		}
		return v * r, s.cfg.Currency
	}
	return v, cur
}

func (s *Shell) chartRange() market.Range { return market.Ranges[s.rng] }

func (s *Shell) selected() (string, bool) {
	r, ok := s.list.Selected()
	if !ok || r.header != "" {
		return "", false
	}
	return r.symbol, true
}

// loadChart asks for the selected symbol's chart over the chosen range,
// showing the cached one meanwhile.
func (s *Shell) loadChart() tea.Cmd {
	sym, ok := s.selected()
	if !ok {
		return nil
	}
	r := s.chartRange()
	if _, have := s.quotes[key(sym, r)]; !have {
		s.fromCache(sym, r)
	}
	s.chart.follow = true
	if s.stale(sym, r) {
		return s.fetch(sym, r)
	}
	return nil
}

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.ContextMenu:
		return s.popup.Open(ctx, m)
	case tickMsg:
		return tea.Batch(s.refresh(false), s.loadChart(), tick())
	case spinMsg:
		s.frame++
		if len(s.inflight) == 0 {
			s.spinning = false
			return nil
		}
		return spin()
	case quoteMsg:
		k := key(m.symbol, m.rng)
		delete(s.inflight, k)
		if m.err != nil {
			s.errs[k] = m.err
			if errors.Is(m.err, market.ErrLimited) {
				return s.bar.Say(m.err.Error())
			}
			return nil
		}
		delete(s.errs, k)
		s.quotes[k], s.at[k] = m.q, m.at
		if m.rng == market.Day && slices.Contains(s.cfg.Symbols, m.symbol) {
			s.rebuild()
			// A symbol in a currency not seen before needs its rate.
			return s.refresh(false)
		}
		return nil
	case searchMsg:
		return s.showFound(ctx, m)
	case tea.KeyPressMsg:
		if cmd, ok := s.act(ctx, m.String()); ok {
			ctx.Stop()
			return cmd
		}
	case tui.FocusMsg, tui.BlurMsg:
	}
	if id := ctx.FocusedID(); id == "list" || id == "chart" {
		s.last = id
	}
	return nil
}

// act runs an app key; false when the key is not one.
func (s *Shell) act(ctx *tui.Ctx, k string) (tea.Cmd, bool) {
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'1') < len(market.Ranges) {
		return s.setRange(int(k[0] - '1')), true
	}
	switch k {
	case "q":
		return tea.Quit, true
	case "ctrl+p", "?":
		s.menu.SetGroups(ctx.Commands())
		s.menuBox.Title = "Commands"
		s.menuBox.Style.Display = tui.DisplayFlex
		ctx.Focus("menu")
	case "a":
		s.bar.Ask(ctx, "Add: ", "a name or symbol: apple, BTC-EUR, gold, VWCE", "", 0, func(_ *tui.Ctx, v string) tea.Cmd {
			return s.search(strings.TrimSpace(v))
		})
	case "d":
		sym, ok := s.selected()
		if !ok {
			return s.bar.Say("Select a symbol first"), true
		}
		s.bar.Confirm(ctx, "Take "+sym+" off the watchlist?", func(*tui.Ctx) tea.Cmd { return s.remove(sym) })
	case "c":
		s.bar.Ask(ctx, "Show prices in: ", "a currency code (EUR, USD, GBP…); empty for each symbol's own", s.cfg.Currency, 0,
			func(_ *tui.Ctx, v string) tea.Cmd { return s.setCurrency(v) })
	case "m":
		return s.setMode((s.mode + 1) % len(modes)), true
	case "<", "shift+left":
		s.chart.step(-1)
	case ">", "shift+right":
		s.chart.step(1)
		s.chart.follow = true
	case "r":
		return tea.Batch(s.bar.Say("Refreshing"), s.refresh(true)), true
	case "]", "+":
		return s.setRange(min(s.rng+1, len(market.Ranges)-1)), true
	case "[", "-":
		return s.setRange(max(s.rng-1, 0)), true
	case "K", "J":
		d := map[string]int{"K": -1, "J": 1}[k]
		s.moveBy(d)
		if err := s.cfg.save(s.cfgPath); err != nil {
			return s.bar.Say("Not saved: " + err.Error()), true
		}
	case "M":
		sym, ok := s.selected()
		if !ok {
			return s.bar.Say("Select a symbol first"), true
		}
		s.moving, s.before = true, slices.Clone(s.cfg.Symbols)
		s.list.selectSymbol(sym)
		ctx.Focus("list")
	default:
		return nil, false
	}
	return nil, true
}

func (s *Shell) setRange(i int) tea.Cmd {
	s.rng = i
	s.cfg.Range = market.Ranges[i].Name
	s.cfg.save(s.cfgPath)
	return s.loadChart()
}

func (s *Shell) search(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	client := s.client
	return tea.Batch(s.bar.Say("Searching for "+text+"…"), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		found, err := client.Search(ctx, text)
		return searchMsg{text, found, err}
	})
}

// showFound offers the search results in the palette's box.
func (s *Shell) showFound(ctx *tui.Ctx, m searchMsg) tea.Cmd {
	if m.err != nil {
		return s.bar.Say("Search failed: " + m.err.Error())
	}
	if len(m.found) == 0 {
		return s.bar.Say("Nothing found for " + m.text)
	}
	var items []widget.MenuItem
	for _, f := range m.found {
		f := f
		items = append(items, widget.MenuItem{Label: f.Symbol + "  " + f.Name, Key: strings.Trim(f.Type+" · "+f.Exchange, " ·"),
			Do: func(ctx *tui.Ctx) tea.Cmd { return s.add(ctx, f.Symbol) }})
	}
	s.menu.SetItems(items)
	s.menuBox.Title = "Add to the watchlist"
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
	return s.bar.Say("")
}

func (s *Shell) add(ctx *tui.Ctx, sym string) tea.Cmd {
	if !slices.Contains(s.cfg.Symbols, sym) {
		s.cfg.Symbols = append(s.cfg.Symbols, sym)
		if err := s.cfg.save(s.cfgPath); err != nil {
			return s.bar.Say("Not saved: " + err.Error())
		}
		s.fromCache(sym, market.Day)
	}
	s.rebuild()
	s.list.selectSymbol(sym)
	ctx.Focus("list")
	return tea.Batch(s.fetch(sym, market.Day), s.loadChart())
}

func (s *Shell) remove(sym string) tea.Cmd {
	s.cfg.Symbols = slices.DeleteFunc(s.cfg.Symbols, func(x string) bool { return x == sym })
	if err := s.cfg.save(s.cfgPath); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	s.cache.Forget(sym)
	for _, r := range market.Ranges {
		delete(s.quotes, key(sym, r))
	}
	s.rebuild()
	return tea.Batch(s.bar.Say("Took "+sym+" off"), s.loadChart())
}

func (s *Shell) setRefresh(v string) tea.Cmd {
	v = strings.TrimSpace(v)
	if _, err := strconv.Atoi(v); err == nil {
		v += "m" // a bare number is minutes
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return s.bar.Say(v + " is not a time: write 5m, 90s or 1h")
	}
	if d < minRefresh {
		return s.bar.Say("At least 30s: Yahoo rate-limits")
	}
	s.cfg.Refresh = short(d)
	if err := s.cfg.save(s.cfgPath); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	return s.bar.Say("Prices refresh every " + short(d))
}

// short writes a duration without its zero parts: 5m, 90s → 1m30s, 1h.
func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (s *Shell) setCurrency(v string) tea.Cmd {
	v = strings.ToUpper(strings.TrimSpace(v))
	if v != "" && (len(v) != 3 || strings.Trim(v, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "") {
		return s.bar.Say(v + " is not a currency code: three letters, like EUR")
	}
	s.cfg.Currency = v
	if err := s.cfg.save(s.cfgPath); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	for _, cur := range s.currencies() {
		s.fromCache(pair(cur, v), market.Day)
	}
	note := "Prices in " + v
	if v == "" {
		note = "Prices in each symbol's own currency"
	}
	return tea.Batch(s.bar.Say(note), s.refresh(false))
}

// moveKey handles a key in move mode, which takes every key until enter or
// esc ends it, as gitt's does for workspace directories.
func (s *Shell) moveKey(k string) tea.Cmd {
	switch k {
	case "up", "k":
		s.moveBy(-1)
	case "down", "j":
		s.moveBy(1)
	case "enter", "M":
		s.moving = false
		if err := s.cfg.save(s.cfgPath); err != nil {
			return s.bar.Say("Not saved: " + err.Error())
		}
		return s.bar.Say("Order saved")
	case "esc":
		sym, _ := s.selected()
		s.moving, s.cfg.Symbols = false, s.before
		s.rebuild()
		s.list.selectSymbol(sym)
		return s.bar.Say("Order unchanged")
	}
	return nil
}

// moveBy swaps the selected symbol with its neighbour in the same group;
// the saved order follows the shown one.
func (s *Shell) moveBy(d int) {
	sym, ok := s.selected()
	rows := s.list.Items
	i := s.list.Index()
	j := i + d
	if !ok || j < 0 || j >= len(rows) || rows[j].header != "" {
		return
	}
	rows[i], rows[j] = rows[j], rows[i]
	var order []string
	for _, r := range rows {
		if r.header == "" {
			order = append(order, r.symbol)
		}
	}
	s.cfg.Symbols = order
	s.rebuild()
	s.list.selectSymbol(sym)
}

// groups order the list by kind, each in the watchlist's own order.
var groups = []struct{ typ, name string }{
	{"EQUITY", "Stocks"}, {"ETF", "ETFs"}, {"MUTUALFUND", "Funds"}, {"INDEX", "Indices"},
	{"FUTURE", "Commodities"}, {"CRYPTOCURRENCY", "Crypto"}, {"CURRENCY", "Currencies"}, {"", "Other"},
}

func groupOf(typ string) int {
	for i, g := range groups {
		if g.typ == typ {
			return i
		}
	}
	return len(groups) - 1
}

type row struct {
	header string
	symbol string
}

func (s *Shell) rebuild() {
	var rows []row
	for gi, g := range groups {
		head := false
		for _, sym := range s.cfg.Symbols {
			if groupOf(s.quotes[key(sym, market.Day)].Type) != gi {
				continue
			}
			if !head {
				rows = append(rows, row{header: g.name})
				head = true
			}
			rows = append(rows, row{symbol: sym})
		}
	}
	s.list.SetItems(rows, func(a, b row) bool { return a == b })
}

// WatchList is the symbols, grouped by kind.
type WatchList struct {
	widget.List[row]
	shell *Shell
}

func (l *WatchList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok && l.shell.moving && ctx.Focused() && k.String() != "ctrl+c" {
		ctx.Stop()
		return l.shell.moveKey(k.String())
	}
	return l.List.Update(ctx, msg)
}

func (l *WatchList) Title() string {
	if c := l.shell.cfg.Currency; c != "" {
		return "Watchlist · " + c
	}
	return "Watchlist"
}

func (l *WatchList) selectSymbol(sym string) {
	for i, r := range l.Items {
		if r.symbol == sym && r.header == "" {
			l.Select(i)
		}
	}
}

func (l *WatchList) Commands() []tui.CommandGroup {
	s := l.shell
	cs := []tui.Command{{Label: "Add a symbol…", Key: "a", Do: s.key("a")}}
	if sym, ok := s.selected(); ok {
		cs = append(cs,
			tui.Command{Label: "Take " + sym + " off…", Key: "d", Do: s.key("d")},
			tui.Command{Label: "Move up", Key: "K", Do: s.key("K")},
			tui.Command{Label: "Move down", Key: "J", Do: s.key("J")},
			tui.Command{Label: "Reorder (move mode)", Key: "M", Do: s.key("M")})
	}
	return []tui.CommandGroup{{Name: "Watchlist", Commands: cs}}
}

func (s *Shell) key(k string) func(*tui.Ctx) tea.Cmd {
	return func(ctx *tui.Ctx) tea.Cmd {
		cmd, _ := s.act(ctx, k)
		return cmd
	}
}

func (s *Shell) Commands() []tui.CommandGroup {
	var ranges []tui.Command
	for i, r := range market.Ranges {
		ranges = append(ranges, tui.Command{Label: "Chart over " + r.Name, Key: fmt.Sprint(i + 1), Do: s.key(fmt.Sprint(i + 1))})
	}
	var shows []tui.Command
	for i, m := range modes {
		if i != s.mode {
			shows = append(shows, tui.Command{Label: "Show " + m.long, Do: func(*tui.Ctx) tea.Cmd { return s.setMode(i) }})
		}
	}
	shows = append(shows, tui.Command{Label: "Next chart form", Key: "m", Do: s.key("m")})
	return []tui.CommandGroup{
		{Name: "Chart", Commands: append(shows, ranges...)},
		{Name: "App", Commands: []tui.Command{
			{Label: "Currency to show prices in…", Key: "c", Do: s.key("c")},
			{Label: "Refresh everything", Key: "r", Do: s.key("r")},
			{Label: "Refresh every… (now " + short(s.cfg.every()) + ")", Do: func(ctx *tui.Ctx) tea.Cmd {
				s.bar.Ask(ctx, "Refresh every: ", "5m, 90s, 1h; at least 30s", short(s.cfg.every()), 0,
					func(_ *tui.Ctx, v string) tea.Cmd { return s.setRefresh(v) })
				return nil
			}},
			{Label: "Quit", Key: "q", Do: s.key("q")},
		}},
	}
}

func newWatchList(s *Shell) *WatchList {
	l := &WatchList{shell: s}
	l.Skip = func(r row) bool { return r.header != "" }
	l.Row = s.row
	l.OnMove = func(*tui.Ctx, row) tea.Cmd { return s.loadChart() }
	return l
}

// row draws a symbol: symbol, name, the day's sparkline, price and change;
// the name and sparkline go first when the pane is narrow.
func (s *Shell) row(r row, w int) string {
	if r.header != "" {
		return bold.Render(r.header)
	}
	q, have := s.quotes[key(r.symbol, market.Day)]
	sym := ansi.Truncate(r.symbol, 9, "…")
	if cur, ok := s.selected(); s.moving && ok && cur == r.symbol {
		sym = "↕ " + ansi.Truncate(r.symbol, 7, "…")
	}
	sym += strings.Repeat(" ", 9-ansi.StringWidth(sym))
	if s.inflight[key(r.symbol, market.Day)] {
		sym += faint.Render(spinner[s.frame%len(spinner)]) + " "
	} else {
		sym += "  "
	}
	if !have {
		note := "loading…"
		if err := s.errs[key(r.symbol, market.Day)]; err != nil {
			note = err.Error()
		}
		return ansi.Truncate(sym+faint.Render(note), w, "…")
	}
	v, cur := s.shown(q.Price, q.Currency)
	price := price(v)
	if cur != s.cfg.Currency {
		price += " " + cur
	}
	_, pct := q.Change()
	right := fmt.Sprintf("%14s  %s", price, change(pct))
	room := w - ansi.StringWidth(sym) - ansi.StringWidth(right)
	mid := ""
	if room >= 24 {
		spark := sparkline(q.Points, q.Prev, 12)
		mid = ansi.Truncate(q.Name, room-15, "…")
		mid += strings.Repeat(" ", room-14-ansi.StringWidth(mid)) + spark + " "
	} else if room > 3 {
		mid = ansi.Truncate(q.Name, room-1, "…")
		mid += strings.Repeat(" ", room-ansi.StringWidth(mid))
	}
	return ansi.Truncate(sym+mid+right, w, "")
}

// change is a percentage with its direction, in the palette's green or red.
func change(pct float64) string {
	t := fmt.Sprintf("%6.2f%%", math.Abs(pct))
	switch {
	case pct > 0:
		return up.Render("▲" + t)
	case pct < 0:
		return down.Render("▼" + t)
	}
	return " " + t
}

func signed(v float64) string {
	if v > 0 {
		return "+" + price(v)
	}
	if v < 0 {
		return "−" + price(-v)
	}
	return price(0)
}

// price writes an amount with two decimals and thousands grouped, more
// decimals below one so small coins keep four significant digits.
func price(v float64) string {
	neg := v < 0
	v = math.Abs(v)
	dec := 2
	if v > 0 && v < 1 {
		dec = min(10, 3-int(math.Floor(math.Log10(v))))
	}
	s := fmt.Sprintf("%.*f", dec, v)
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// sparkline draws points in w cells of block heights, green when the last
// is above prev, red below.
func sparkline(pts []market.Point, prev float64, w int) string {
	if len(pts) < 2 {
		return strings.Repeat(" ", w)
	}
	lo, hi := pts[0].V, pts[0].V
	for _, p := range pts {
		lo, hi = min(lo, p.V), max(hi, p.V)
	}
	const blocks = "▁▂▃▄▅▆▇█"
	var b strings.Builder
	for x := range w {
		v := pts[min(len(pts)-1, x*len(pts)/w)].V
		i := 0
		if hi > lo {
			i = int((v - lo) / (hi - lo) * 7.999)
		}
		b.WriteRune([]rune(blocks)[i])
	}
	st := up
	if pts[len(pts)-1].V < prev {
		st = down
	}
	// Reverse off: in the selected row the reverse would swap block and
	// background, drawing the chart upside down. The reset after it turns
	// the row's reverse back on.
	return "\x1b[27m" + st.Render(b.String())
}

// Info is the selected symbol's details above its chart.
type Info struct{ shell *Shell }

func (*Info) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

func (i *Info) Render(_ *tui.Ctx, w, h int) string {
	s := i.shell
	sym, ok := s.selected()
	if !ok {
		if len(s.cfg.Symbols) == 0 {
			return "Nothing on the watchlist yet: a adds a stock, fund, coin or commodity."
		}
		return ""
	}
	k := key(sym, market.Day)
	q, have := s.quotes[k]
	if !have {
		if err := s.errs[k]; err != nil {
			return sym + "\n" + err.Error()
		}
		return sym + "\n" + faint.Render("loading…")
	}
	kind := groups[groupOf(q.Type)].name
	lines := []string{bold.Render(q.Name) + faint.Render(" · "+sym+" · "+q.Exchange+" · "+strings.TrimSuffix(kind, "s"))}
	abs, pct := q.Change()
	line := bold.Render(price(q.Price)+" "+q.Currency) + "  "
	if v, cur := s.shown(q.Price, q.Currency); cur != q.Currency {
		line += faint.Render("≈ "+price(v)+" "+cur) + "  "
	}
	line += change(pct) + "  " + signed(abs) + faint.Render(" today")
	lines = append(lines, line,
		fmt.Sprintf("%s %s – %s   %s %s – %s", faint.Render("Day"), price(q.DayLow), price(q.DayHigh),
			faint.Render("52 weeks"), price(q.YearLow), price(q.YearHigh)))
	note := "as of " + q.Time.In(time.Local).Format("Mon 15:04")
	if age := s.now().Sub(s.at[k]); age >= 2*time.Minute {
		note += " · read " + ago(age)
	}
	if err := s.errs[k]; err != nil {
		note += " · last update failed: " + err.Error()
	}
	lines = append(lines, faint.Render(note))
	for j := range lines {
		lines[j] = ansi.Truncate(lines[j], w, "…")
	}
	return strings.Join(lines[:min(len(lines), h)], "\n")
}

func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// Chart forms, m going through them in turn.
const (
	modeLine = iota
	modeCandles
	modeGains
)

var modes = []struct{ name, long string }{
	{"line", "the price as a line"}, {"candles", "candles (open, high, low, close)"},
	{"gains", "the change per point (gains and losses)"},
}

func (s *Shell) setMode(i int) tea.Cmd {
	s.mode, s.chart.follow = i, true
	s.cfg.Chart = modes[i].name
	if err := s.cfg.save(s.cfgPath); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	return nil
}

// Chart is the selected symbol over the chosen range: its price as a line,
// scaled to fit, with the low, high and average marked; as candles, one per
// interval (or group of them); or the change from each point to the next,
// as bars up or down from zero.
type Chart struct {
	widget.Bars
	shell  *Shell
	pts    []market.Point // as drawn, in the shown currency
	follow bool           // the cursor stays on the latest point
}

func (c *Chart) quote() (market.Quote, bool) {
	sym, ok := c.shell.selected()
	if !ok {
		return market.Quote{}, false
	}
	q, ok := c.shell.quotes[key(sym, c.shell.chartRange())]
	return q, ok
}

func (c *Chart) Title() string {
	s := c.shell
	r := s.chartRange()
	sym, sel := s.selected()
	if !sel {
		return r.Name
	}
	t := sym + " · " + r.Name
	q, ok := c.quote()
	if !ok {
		return t
	}
	if len(q.Points) > 0 && q.Prev != 0 {
		last := q.Points[len(q.Points)-1].V
		t += " " + change((last-q.Prev)/q.Prev*100)
	}
	switch s.mode {
	case modeCandles:
		t += " · candles"
	case modeGains:
		t += " · change per " + market.Ranges[s.rng].Interval
	}
	return t
}

func (c *Chart) Render(ctx *tui.Ctx, w, h int) string {
	s := c.shell
	q, ok := c.quote()
	c.Values, c.Guides, c.Message, c.Count = nil, nil, "", 60
	if !ok || len(q.Points) == 0 {
		c.pts, c.OHLC, c.Marks, c.Fit, c.Fill, c.Top, c.Bottom = nil, nil, nil, false, false, 0, 0
		c.YLabel, c.Label = func(float64) string { return "" }, nil
		switch sym, sel := s.selected(); {
		case !sel:
		case s.errs[key(sym, s.chartRange())] != nil:
			c.Message = s.errs[key(sym, s.chartRange())].Error()
		case ok:
			c.Message = "No prices over " + s.chartRange().Name
		default:
			c.Message = "Loading…"
		}
		return c.Bars.Render(ctx, w, h)
	}
	r, conv := s.rate(q.Currency)
	if !conv {
		r = 1
	}
	c.pts = make([]market.Point, len(q.Points))
	for i, p := range q.Points {
		c.pts[i] = p.Scale(r)
	}
	prev := q.Prev * r
	c.Fill, c.OHLC = s.mode == modeGains, nil
	if s.mode == modeGains {
		c.Fit = false
		top := 0.0
		for i, p := range c.pts {
			from := prev
			if i > 0 {
				from = c.pts[i-1].V
			}
			d := p.V - from
			c.Values = append(c.Values, d)
			top = max(top, math.Abs(d))
		}
		c.Top, c.Bottom = top, -top
		c.YLabel = signed
		c.Colour = func(v float64) string {
			if v < 0 {
				return "1"
			}
			return "2"
		}
	} else {
		c.Fit = true
		lo, hi, sum := c.pts[0].V, c.pts[0].V, 0.0
		for _, p := range c.pts {
			c.Values = append(c.Values, p.V)
			lo, hi, sum = min(lo, p.V), max(hi, p.V), sum+p.V
		}
		pad := (hi - lo) * 0.08
		c.Top, c.Bottom = hi+pad, lo-pad
		if s.mode == modeCandles {
			for _, p := range c.pts {
				o, h, l, cl := p.OHLC()
				c.OHLC = append(c.OHLC, widget.OHLC{Open: o, High: h, Low: l, Close: cl})
				lo, hi = min(lo, l), max(hi, h)
			}
			pad = (hi - lo) * 0.08
			c.Top, c.Bottom = hi+pad, lo-pad
		}
		c.Guides = []float64{hi, sum / float64(len(c.pts)), lo}
		c.YLabel = price
		c.Colour = func(v float64) string {
			if v < prev {
				return "1"
			}
			return "2"
		}
	}
	if c.follow || c.Cursor >= len(c.Values) {
		c.Cursor = len(c.Values) - 1
	}
	c.Label = c.label
	c.Marks = nil
	for _, ses := range q.Sessions {
		for _, t := range []time.Time{ses.Open, ses.Close} {
			// The first point at or after it, if the chart reaches past it.
			i, _ := slices.BinarySearchFunc(c.pts, t, func(p market.Point, t time.Time) int { return p.T.Compare(t) })
			if i > 0 && i < len(c.pts) {
				c.Marks = append(c.Marks, i)
			}
		}
	}
	return c.Bars.Render(ctx, w, h)
}

// label marks the x-axis where a new period starts: a quarter hour, an
// hour, a day, a month or a year, as fits the range.
func (c *Chart) label(i int) string {
	g := c.Group()
	if i < g || i >= len(c.pts) {
		return ""
	}
	t, p := c.pts[i].T.In(time.Local), c.pts[i-g].T.In(time.Local)
	switch c.shell.chartRange().Name {
	case "1H":
		if t.Truncate(15*time.Minute) != p.Truncate(15*time.Minute) {
			return t.Truncate(15 * time.Minute).Format("15:04")
		}
	case "1D":
		if t.Hour() != p.Hour() {
			return t.Format("15:00")
		}
	case "5D":
		if t.YearDay() != p.YearDay() {
			return t.Format("Mon")
		}
	case "1M":
		if t.YearDay() != p.YearDay() {
			return t.Format("02.01.")
		}
	case "5Y", "Max":
		if t.Year() != p.Year() {
			return t.Format("2006")
		}
	default:
		if t.Month() != p.Month() {
			return t.Format("Jan")
		}
	}
	return ""
}

// The chart takes no focus, so arrows and Tab pass it by: its cursor
// follows the pointer over it, and < and > move it from anywhere.
func (*Chart) Focusable() bool { return false }

func (c *Chart) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.Hover:
		ctx.Stop()
		if m.Out {
			if !c.follow {
				c.follow = true
				ctx.Changed()
			}
			return nil
		}
		if i, ok := c.IndexAt(m.X); ok && (i != c.Cursor || c.follow) {
			c.Cursor, c.follow = i, i >= len(c.Values)-c.Group()
			ctx.Changed()
		}
	case tui.Click:
		ctx.Stop()
		if i, ok := c.IndexAt(m.X); ok {
			c.Cursor, c.follow = i, i >= len(c.Values)-c.Group()
		}
	}
	return nil
}

// step moves the cursor a group of points; at the latest it follows again.
func (c *Chart) step(d int) {
	if len(c.Values) == 0 {
		return
	}
	g := c.Group()
	c.Cursor = max(0, min((len(c.Values)-1)/g*g, c.Cursor/g*g+d*g))
	c.follow = c.Cursor >= len(c.Values)-g
}

// statusLine says what is being asked for, then the point under the
// chart's cursor, or what move mode does.
func (s *Shell) statusLine() string {
	busy := ""
	if n := len(s.inflight); n > 0 {
		busy = fmt.Sprintf("%s Updating %d · ", spinner[s.frame%len(spinner)], n)
	}
	return busy + s.cursorLine()
}

func (s *Shell) cursorLine() string {
	if s.moving {
		sym, _ := s.selected()
		return "Moving " + bold.Render(sym) + " · ↑↓ moves within its group · enter keeps · esc puts back"
	}
	c := s.chart
	if len(c.pts) == 0 || c.Cursor >= len(c.pts) || len(c.Values) != len(c.pts) {
		return ""
	}
	g := c.Group()
	from := c.Cursor / g * g
	to := min(len(c.pts), from+g) - 1
	q, _ := c.quote()
	_, cur := s.shown(0, q.Currency)
	layout := "Mon 02.01. 15:04"
	if r := s.chartRange().Interval; strings.HasSuffix(r, "d") || strings.HasSuffix(r, "wk") || strings.HasSuffix(r, "mo") {
		layout = "Mon 02.01.2006"
	}
	when := c.pts[from].T.In(time.Local).Format(layout)
	if to > from {
		when += " – " + c.pts[to].T.In(time.Local).Format(layout)
	}
	if s.mode == modeCandles {
		o, h, l, _ := c.pts[from].OHLC()
		for _, p := range c.pts[from : to+1] {
			_, ph, pl, _ := p.OHLC()
			h, l = max(h, ph), min(l, pl)
		}
		return fmt.Sprintf("%s  %s %s  %s %s  %s %s  %s %s", when, faint.Render("open"), price(o), faint.Render("high"), price(h),
			faint.Render("low"), price(l), faint.Render("close"), bold.Render(price(c.pts[to].V)+" "+cur))
	}
	if s.mode == modeGains {
		sum := 0.0
		for j := from; j <= to; j++ {
			sum += c.Values[j]
		}
		return when + "  " + bold.Render(signed(sum)+" "+cur)
	}
	return when + "  " + bold.Render(price(c.pts[to].V)+" "+cur)
}

func tree(s *Shell) *tui.Node {
	s.list = newWatchList(s)
	s.info = &Info{shell: s}
	s.chart = &Chart{shell: s, Bars: widget.Bars{Now: -1}, follow: true}
	s.bar = &widget.StatusBar{ID: "status", Line: s.statusLine,
		Hints:   "a add · d remove · 1-9 range · m line, candles or gains · < > cursor · c currency · ctrl+p commands · q quit",
		OnClose: func(ctx *tui.Ctx) { ctx.Focus(s.last) }}
	s.menu = widget.NewMenu()
	s.menu.OnClose = func(ctx *tui.Ctx) {
		s.menuBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.last)
	}
	s.popup = widget.NewPopupMenu("context")
	pane := func(st *tui.Style) { st.Border = true; st.Padding = tui.Edges{Left: 1, Right: 1} }
	s.menuBox = tui.El(s.menu, tui.ID("menu"), tui.Title("Commands"), tui.With(func(st *tui.Style) {
		st.Float, st.Border, st.Display = true, true, tui.DisplayNone
		st.Padding = tui.Edges{Left: 1, Right: 1}
	}))
	return tui.El(s, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Direction = tui.Row; st.Grow = 1 }), tui.Kids(
			tui.El(s.list, tui.ID("list"), tui.With(func(st *tui.Style) { pane(st); st.Width = tui.Pct(50) })),
			tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Grow = 1 }), tui.Kids(
				tui.El(s.info, tui.ID("info"), tui.Title("Details"), tui.With(func(st *tui.Style) { pane(st); st.Height = tui.C(6) })),
				tui.El(s.chart, tui.ID("chart"), tui.With(func(st *tui.Style) { pane(st); st.Grow = 1 })),
			)),
		)),
		tui.El(s.bar, tui.ID("status"), tui.With(func(st *tui.Style) { st.Padding = tui.Edges{Left: 1, Right: 1} })),
		s.menuBox, s.popup.Node(),
	))
}

func newShell(cfg Config, cfgPath string, client *market.Client, cache market.Cache, now func() time.Time) *Shell {
	s := &Shell{cfg: cfg, cfgPath: cfgPath, client: client, cache: cache, now: now,
		quotes: map[string]market.Quote{}, at: map[string]time.Time{}, tried: map[string]time.Time{},
		errs: map[string]error{}, inflight: map[string]bool{}, slots: make(chan struct{}, 4), last: "list"}
	s.rng = 1
	for i, r := range market.Ranges {
		if r.Name == cfg.Range {
			s.rng = i
		}
	}
	for i, m := range modes {
		if m.name == cfg.Chart {
			s.mode = i
		}
	}
	return s
}

func main() {
	cfgPath := flag.String("config", "", "settings file (default: user config dir, tui/market.yaml)")
	flag.Parse()
	if *cfgPath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			fail(err)
		}
		*cfgPath = filepath.Join(dir, "tui", "market.yaml")
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fail(err)
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		fail(err)
	}
	s := newShell(cfg, *cfgPath, &market.Client{}, market.Cache{Dir: filepath.Join(cacheDir, "tui", "market")}, time.Now)
	if _, err := tea.NewProgram(tui.New(tree(s))).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
