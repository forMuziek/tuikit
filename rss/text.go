package rss

import (
	"strings"

	"golang.org/x/net/html"
)

var blocks = map[string]int{
	"p": 2, "div": 2, "blockquote": 2, "pre": 2, "ul": 2, "ol": 2, "table": 2, "figure": 2, "hr": 2,
	"h1": 2, "h2": 2, "h3": 2, "h4": 2, "h5": 2, "h6": 2,
	"br": 1, "li": 1, "tr": 1,
}

// Text flattens feed HTML to plain paragraphs: block tags become line breaks,
// list items get bullets, script and style are dropped.
func Text(s string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	skip, space := 0, false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		case html.TextToken:
			if skip > 0 {
				continue
			}
			raw := string(z.Text())
			words := strings.Fields(raw)
			space = space || strings.TrimLeft(raw, " \t\r\n") != raw
			if len(words) == 0 {
				continue
			}
			if space && b.Len() > 0 && !endsWith(&b, "\n", " ") {
				b.WriteByte(' ')
			}
			b.WriteString(strings.Join(words, " "))
			space = strings.TrimRight(raw, " \t\r\n") != raw
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if tag == "script" || tag == "style" {
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			}
			n, ok := blocks[tag]
			if !ok {
				continue
			}
			space = false
			if tag == "br" {
				b.WriteByte('\n')
				continue
			}
			if b.Len() > 0 {
				trail := b.Len() - len(strings.TrimRight(b.String(), "\n"))
				for ; trail < n; trail++ {
					b.WriteByte('\n')
				}
			}
			if tag == "li" && tt == html.StartTagToken {
				b.WriteString("• ")
			}
		}
	}
}

func endsWith(b *strings.Builder, suffixes ...string) bool {
	s := b.String()
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}
