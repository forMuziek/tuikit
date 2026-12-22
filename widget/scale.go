package widget

import (
	"fmt"
	"strings"
)

// Shade is how xterm draws slot 16–255: a 6×6×6 cube, then 24 greys. Slots
// 0–15 are the theme's, so their shade is a guess at the usual one.
func Shade(slot int) (r, g, b int) {
	switch {
	case slot >= 232:
		v := 8 + 10*(slot-232)
		return v, v, v
	case slot >= 16:
		i := slot - 16
		level := func(n int) int {
			if n == 0 {
				return 0
			}
			return 55 + 40*n
		}
		return level(i / 36), level(i / 6 % 6), level(i % 6)
	case slot == 7 || slot >= 9:
		return 220, 220, 220
	}
	return 40, 40, 40
}

// Contrast is black or white, whichever reads on slot.
func Contrast(slot int) int {
	r, g, b := Shade(slot)
	if 0.2126*float64(r)+0.7152*float64(g)+0.0722*float64(b) > 135 {
		return 16
	}
	return 231
}

// Swatch is text on slot's colour, in the contrasting ink.
func Swatch(slot int, text string) string {
	if slot < 0 {
		return text
	}
	return fmt.Sprintf("\x1b[38;5;%d;48;5;%dm%s\x1b[m", Contrast(slot), slot, text)
}

// Step is where a colour scale's next slot begins.
type Step struct {
	From float64
	Slot int
}

// Scale maps values to 256-colour palette slots, each step from its From up
// to the next one. A data scale is content, as a picture's colours are, and a
// slot is still the terminal's to render.
type Scale []Step

// Slot is v's colour, -1 below the first step or for NaN.
func (s Scale) Slot(v float64) int {
	slot := -1
	for _, st := range s {
		if v >= st.From {
			slot = st.Slot
		}
	}
	return slot
}

// label is step i's lower bound as the legend writes it; a first step far
// below the rest is "below the next".
func (s Scale) label(i int) string {
	if i == 0 && len(s) > 1 && s[0].From <= -50 {
		return fmt.Sprintf("<%g", s[1].From)
	}
	return fmt.Sprintf("%g", s[i].From)
}

// Bar lays the scale out on one line of at most w cells: each step a run of
// its colour with its lower bound written in it, all runs as wide. Where w is
// too narrow for that, the runs shrink and the bounds that no longer fit are
// left out, so a narrow bar loses numbers, never colours.
func (s Scale) Bar(w int) string {
	if len(s) == 0 || w < len(s) {
		return ""
	}
	widest := 0
	for i := range s {
		widest = max(widest, len([]rune(s.label(i))))
	}
	run := min(widest+2, w/len(s))
	var b strings.Builder
	for i, st := range s {
		text := " " + s.label(i)
		if len([]rune(text)) > run {
			text = ""
		}
		b.WriteString(Swatch(st.Slot, text+strings.Repeat(" ", run-len([]rune(text)))))
	}
	return b.String()
}
