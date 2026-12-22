package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"tui/widget"
)

func strip(s string) string { return ansi.Strip(s) }

func TestInlineRealigned(t *testing.T) {
	// gofmt realigned the fields when one got a longer name: the file must
	// read as it is now, with the old line shown only for the renamed one.
	d := strings.Join([]string{
		"@@ -1,4 +1,4 @@",
		"-\tmid     string",
		"-\tchPath  string",
		"-\tdiffKey string",
		"+\tmid        string",
		"+\tchPath     string",
		"+\tloadedDiff string",
		" }",
	}, "\n")
	text, marks, _ := renderDiff(d, "x.txt", diffWhole, nil)
	want := strings.Join([]string{
		"   1▎     mid        string",
		"   2▎     chPath     string",
		"    ▎     diffKey string",
		"   3▎     loadedDiff string",
		"   4  }",
	}, "\n")
	if got := strip(text); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// "mid" gained three spaces: exactly three marked as added.
	_, now, cut, ok := wordDiff("\tmid     string", "\tmid        string")
	added := 0
	for _, m := range now {
		if m == widget.MarkAdded {
			added++
		}
	}
	if !ok || cut || added != 3 {
		t.Errorf("%d spaces marked added (cut %v), want 3", added, cut)
	}
	if fmt.Sprint(marks) != "[0]" {
		t.Errorf("marks %v: one run of changes from line 0", marks)
	}
}

func TestInlineUnpaired(t *testing.T) {
	d := "@@ -1,3 +1,3 @@\n a\n-completely different old line here\n+nothing alike at all now\n b\n+// added"
	text, marks, _ := renderDiff(d, "x.txt", diffWhole, nil)
	want := "   1  a\n    ▎ completely different old line here\n   2▎ nothing alike at all now\n   3  b\n   4▎ // added"
	if got := strip(text); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if fmt.Sprint(marks) != "[1 4]" {
		t.Errorf("marks %v", marks)
	}
	if got, _, _ := renderDiff("new file, 2 lines\n+a\n+b", "x.txt", diffWhole, nil); strip(got) != "   1▎ a\n   2▎ b" {
		t.Errorf("new file:\n%s", strip(got))
	}
}

func TestHunks(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		l := fmt.Sprintf(" line %d", i)
		if i == 20 {
			l = "-line 20\n+line twenty"
		}
		lines = append(lines, l)
	}
	d := "@@ -1,40 +1,40 @@\n" + strings.Join(lines, "\n")
	text, marks, gaps := renderDiff(d, "x.txt", diffHunks, map[int]int{})
	got := strip(text)
	for _, want := range []string{"··· 16 unchanged lines · e shows 10 more ···", "  17  line 17", "  20▎ line twenty", "  23  line 23", "··· 17 unchanged lines"} {
		if !strings.Contains(got, want) {
			t.Errorf("hunks lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "line 16\n") || len(gaps) != 2 || len(marks) != 1 {
		t.Errorf("gaps %v marks %v:\n%s", gaps, marks, got)
	}
	text, _, _ = renderDiff(d, "x.txt", diffHunks, map[int]int{0: 10})
	if got := strip(text); !strings.Contains(got, "   1  line 1") || !strings.Contains(got, "··· 6 unchanged lines · e shows 6 more ···") {
		t.Errorf("expanded:\n%s", got)
	}
}
