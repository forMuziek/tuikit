// Package market reads prices from Yahoo Finance's chart and search
// endpoints: unofficial, keyless, and liable to change or rate-limit without
// notice, so errors say which.
package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is Yahoo's query host; tests point Client.Base at their own.
const DefaultBase = "https://query1.finance.yahoo.com"

type Client struct {
	Base string
	HTTP *http.Client
}

// Range is a chart span and the spacing of its points, chosen to give a
// few hundred points at most.
type Range struct {
	Name     string // as the app shows it: "1D"
	Span     string // Yahoo's range: "1d"
	Interval string
	// Last keeps only the points of that last stretch: Yahoo's shortest
	// range is a day.
	Last time.Duration
	// Fresh is how long a cached chart of this range is used before asking
	// again.
	Fresh time.Duration
	// PrePost includes trading before the open and after the close, so the
	// sessions' opens and closes fall inside the chart.
	PrePost bool
}

var Ranges = []Range{
	{Name: "1H", Span: "1d", Interval: "1m", Last: time.Hour, Fresh: time.Minute, PrePost: true},
	{Name: "1D", Span: "1d", Interval: "5m", Fresh: time.Minute, PrePost: true},
	{Name: "5D", Span: "5d", Interval: "15m", Fresh: 5 * time.Minute, PrePost: true},
	{Name: "1M", Span: "1mo", Interval: "1h", Fresh: 15 * time.Minute, PrePost: true},
	{Name: "6M", Span: "6mo", Interval: "1d", Fresh: time.Hour},
	{Name: "YTD", Span: "ytd", Interval: "1d", Fresh: time.Hour},
	{Name: "1Y", Span: "1y", Interval: "1d", Fresh: time.Hour},
	{Name: "5Y", Span: "5y", Interval: "1wk", Fresh: 6 * time.Hour},
	{Name: "Max", Span: "max", Interval: "1mo", Fresh: 24 * time.Hour},
}

// Day is the range the list shows: the price, the day's change and its
// sparkline.
var Day = Ranges[1]

// Point is one interval: V its close, and its open, high and low (all V
// where Yahoo left them out, and in charts cached before they were kept).
type Point struct {
	T               time.Time
	V               float64
	Open, High, Low float64 `json:",omitempty"`
}

// OHLC is the point's open, high, low and close, filled in from the close
// where missing.
func (p Point) OHLC() (o, h, l, c float64) {
	o, h, l = p.Open, p.High, p.Low
	if o == 0 {
		o = p.V
	}
	if h == 0 {
		h = max(o, p.V)
	}
	if l == 0 {
		l = min(o, p.V)
	}
	return o, h, l, p.V
}

// Quote is a symbol's price and its chart over one range. Prev is the
// close before the range began: for 1D, the previous day's close, which
// the day's change is measured from.
type Quote struct {
	Symbol   string
	Name     string
	Type     string // EQUITY, ETF, CRYPTOCURRENCY, FUTURE, CURRENCY, INDEX, MUTUALFUND
	Exchange string
	Currency string // in major units: pence are turned into pounds
	Price    float64
	Prev     float64
	Time     time.Time // of Price
	DayLow   float64
	DayHigh  float64
	YearLow  float64
	YearHigh float64
	Points   []Point
	// Sessions are the regular trading hours within the chart, for
	// intraday ranges of what has them (not coins, which trade all day).
	Sessions []Session `json:",omitempty"`
}

type Session struct{ Open, Close time.Time }

// Change is Price against Prev, and as a percentage of it.
func (q Quote) Change() (abs, pct float64) {
	if q.Prev == 0 {
		return 0, 0
	}
	abs = q.Price - q.Prev
	return abs, abs / q.Prev * 100
}

// minor are currencies Yahoo quotes in hundredths: London in pence,
// Johannesburg in cents, Tel Aviv in agorot.
var minor = map[string]string{"GBp": "GBP", "GBX": "GBP", "ZAc": "ZAR", "ILA": "ILS"}

// ErrNotFound is a symbol Yahoo has no data for.
var ErrNotFound = errors.New("no such symbol")

// ErrLimited is Yahoo refusing for too many requests.
var ErrLimited = errors.New("Yahoo is rate-limiting: try again in a minute")

func (c *Client) get(ctx context.Context, path string, q url.Values, into any) error {
	base := c.Base
	if base == "" {
		base = DefaultBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	// Yahoo turns away Go's default user agent with 429s.
	req.Header.Set("User-Agent", "Mozilla/5.0")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNotFound: // a 404 carries the chart error
	case http.StatusTooManyRequests:
		return ErrLimited
	default:
		return fmt.Errorf("Yahoo answered %s", resp.Status)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("Yahoo's answer did not read (%v): the API may have changed", err)
	}
	return nil
}

type chartJSON struct {
	Chart struct {
		Result []struct {
			Meta struct {
				Symbol             string   `json:"symbol"`
				Currency           string   `json:"currency"`
				InstrumentType     string   `json:"instrumentType"`
				FullExchangeName   string   `json:"fullExchangeName"`
				ExchangeName       string   `json:"exchangeName"`
				LongName           string   `json:"longName"`
				ShortName          string   `json:"shortName"`
				RegularMarketPrice float64  `json:"regularMarketPrice"`
				RegularMarketTime  int64    `json:"regularMarketTime"`
				PreviousClose      *float64 `json:"previousClose"`
				ChartPreviousClose float64  `json:"chartPreviousClose"`
				DayHigh            float64  `json:"regularMarketDayHigh"`
				DayLow             float64  `json:"regularMarketDayLow"`
				YearHigh           float64  `json:"fiftyTwoWeekHigh"`
				YearLow            float64  `json:"fiftyTwoWeekLow"`
				// An object of pre, regular and post day lists with
				// includePrePost, else the regular day list alone.
				TradingPeriods json.RawMessage `json:"tradingPeriods"`
			} `json:"meta"`
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Open  []*float64 `json:"open"`
					High  []*float64 `json:"high"`
					Low   []*float64 `json:"low"`
					Close []*float64 `json:"close"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

// Chart reads a symbol's quote and its points over r.
func (c *Client) Chart(ctx context.Context, symbol string, r Range) (Quote, error) {
	var j chartJSON
	q := url.Values{"range": {r.Span}, "interval": {r.Interval}}
	if r.PrePost {
		q.Set("includePrePost", "true")
	}
	if err := c.get(ctx, "/v8/finance/chart/"+url.PathEscape(symbol), q, &j); err != nil {
		return Quote{}, err
	}
	if e := j.Chart.Error; e != nil {
		if e.Code == "Not Found" {
			return Quote{}, fmt.Errorf("%s: %w", symbol, ErrNotFound)
		}
		return Quote{}, fmt.Errorf("%s: %s", symbol, e.Description)
	}
	if len(j.Chart.Result) == 0 {
		return Quote{}, fmt.Errorf("%s: %w", symbol, ErrNotFound)
	}
	res := j.Chart.Result[0]
	m := res.Meta
	out := Quote{
		Symbol: m.Symbol, Type: m.InstrumentType, Currency: m.Currency,
		Name: m.LongName, Exchange: m.FullExchangeName,
		Price: m.RegularMarketPrice, Prev: m.ChartPreviousClose,
		Time:   time.Unix(m.RegularMarketTime, 0),
		DayLow: m.DayLow, DayHigh: m.DayHigh, YearLow: m.YearLow, YearHigh: m.YearHigh,
	}
	if out.Name == "" {
		out.Name = m.ShortName
	}
	if out.Exchange == "" {
		out.Exchange = m.ExchangeName
	}
	// Over one day the chart's previous close is the day before's; over
	// longer spans it is the one before the span, and previousClose, when
	// given, is still yesterday's.
	if r.Span == "1d" && m.PreviousClose != nil {
		out.Prev = *m.PreviousClose
	}
	var opens, highs, lows, closes []*float64
	if qs := res.Indicators.Quote; len(qs) > 0 {
		opens, highs, lows, closes = qs[0].Open, qs[0].High, qs[0].Low, qs[0].Close
	}
	at := func(vs []*float64, i int) float64 {
		if i < len(vs) && vs[i] != nil {
			return *vs[i]
		}
		return 0
	}
	for i, t := range res.Timestamp {
		if i < len(closes) && closes[i] != nil {
			out.Points = append(out.Points, Point{T: time.Unix(t, 0), V: *closes[i],
				Open: at(opens, i), High: at(highs, i), Low: at(lows, i)})
		}
	}
	if out.Type != "CRYPTOCURRENCY" {
		out.Sessions = sessions(m.TradingPeriods)
	}
	if r.Last > 0 && len(out.Points) > 0 {
		cut := out.Points[len(out.Points)-1].T.Add(-r.Last)
		i := 0
		for i < len(out.Points) && !out.Points[i].T.After(cut) {
			i++
		}
		if i > 0 {
			out.Prev = out.Points[i-1].V
		}
		out.Points = out.Points[i:]
	}
	if major, ok := minor[out.Currency]; ok {
		out.Currency = major
		out.scale(0.01)
	}
	return out, nil
}

// sessions reads the regular trading hours from either shape of
// tradingPeriods; a session of most of a day says the market hardly
// closes (coins, futures), and is left out.
func sessions(raw json.RawMessage) []Session {
	type period struct{ Start, End int64 }
	var days [][]period
	var split struct{ Regular [][]period }
	if json.Unmarshal(raw, &split) == nil && len(split.Regular) > 0 {
		days = split.Regular
	} else if json.Unmarshal(raw, &days) != nil {
		return nil
	}
	var out []Session
	for _, d := range days {
		for _, p := range d {
			if p.End > p.Start && p.End-p.Start < 23*3600 {
				out = append(out, Session{time.Unix(p.Start, 0), time.Unix(p.End, 0)})
			}
		}
	}
	return out
}

func (q *Quote) scale(f float64) {
	q.Price *= f
	q.Prev *= f
	q.DayLow *= f
	q.DayHigh *= f
	q.YearLow *= f
	q.YearHigh *= f
	for i := range q.Points {
		q.Points[i] = q.Points[i].Scale(f)
	}
}

// Scale is the point with every price times f: pence to pounds, or into
// another currency.
func (p Point) Scale(f float64) Point {
	p.V, p.Open, p.High, p.Low = p.V*f, p.Open*f, p.High*f, p.Low*f
	return p
}

// Rate is what one unit of from costs in to, from Yahoo's currency pair.
func (c *Client) Rate(ctx context.Context, from, to string) (float64, error) {
	if strings.EqualFold(from, to) {
		return 1, nil
	}
	q, err := c.Chart(ctx, strings.ToUpper(from+to)+"=X", Day)
	if errors.Is(err, ErrNotFound) {
		return 0, fmt.Errorf("no rate from %s to %s", from, to)
	}
	if err != nil {
		return 0, err
	}
	if q.Price <= 0 {
		return 0, fmt.Errorf("no rate from %s to %s", from, to)
	}
	return q.Price, nil
}

// Found is a search result.
type Found struct {
	Symbol   string
	Name     string
	Type     string // as Yahoo shows it: Equity, ETF, Cryptocurrency, Futures…
	Exchange string
}

// Search finds symbols by name or symbol.
func (c *Client) Search(ctx context.Context, text string) ([]Found, error) {
	var j struct {
		Quotes []struct {
			Symbol    string `json:"symbol"`
			ShortName string `json:"shortname"`
			LongName  string `json:"longname"`
			TypeDisp  string `json:"typeDisp"`
			ExchDisp  string `json:"exchDisp"`
		} `json:"quotes"`
	}
	q := url.Values{"q": {text}, "quotesCount": {"12"}, "newsCount": {"0"}, "listsCount": {"0"}}
	if err := c.get(ctx, "/v1/finance/search", q, &j); err != nil {
		return nil, err
	}
	var out []Found
	for _, r := range j.Quotes {
		if r.Symbol == "" {
			continue
		}
		name := r.LongName
		if name == "" {
			name = r.ShortName
		}
		out = append(out, Found{Symbol: r.Symbol, Name: name, Type: r.TypeDisp, Exchange: r.ExchDisp})
	}
	return out, nil
}
