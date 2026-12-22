package widget

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestScaleBar(t *testing.T) {
	s := Scale{{-99, 53}, {-20, 55}, {0, 45}, {10, 228}, {30, 161}}
	wide := s.Bar(80)
	if got := ansi.StringWidth(wide); got != 5*6 { // "<-20" and two spaces per run
		t.Errorf("wide bar is %d cells, want 30: %q", got, ansi.Strip(wide))
	}
	for _, want := range []string{"<-20", "-20", " 0 ", "10", "30"} {
		if !strings.Contains(ansi.Strip(wide), want) {
			t.Errorf("no %q in %q", want, ansi.Strip(wide))
		}
	}
	if n := strings.Count(wide, "48;5;"); n != len(s) {
		t.Errorf("%d colour runs, want %d", n, len(s))
	}

	narrow := s.Bar(14)
	if got := ansi.StringWidth(narrow); got > 14 {
		t.Errorf("narrow bar is %d cells, over 14", got)
	}
	if n := strings.Count(narrow, "48;5;"); n != len(s) {
		t.Errorf("narrow bar dropped colours: %d runs, want %d", n, len(s))
	}
	if strings.Contains(ansi.Strip(narrow), "<-20") {
		t.Errorf("a bound wider than its run was written: %q", ansi.Strip(narrow))
	}
	if s.Bar(3) != "" {
		t.Error("a bar narrower than its steps was drawn")
	}
}
