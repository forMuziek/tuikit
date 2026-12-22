package host

import (
	"slices"
	"testing"
)

func TestSplitTreeLayoutAndNav(t *testing.T) {
	root := NewLeaf(1, "gitt", nil, "")
	if !root.SplitPane(1, SplitRow, NewLeaf(2, "rss", nil, "")) {
		t.Fatal("first split failed")
	}
	if !root.SplitPane(2, SplitCol, NewLeaf(3, "weather", nil, "")) {
		t.Fatal("second split failed")
	}

	rects, divs := root.Layout(100, 40)
	if len(rects) != 3 || len(divs) != 2 {
		t.Fatalf("rects=%d divs=%d, want 3, 2", len(rects), len(divs))
	}
	want := []PaneRect{
		{ID: 1, X: 0, Y: 0, W: 50, H: 40},
		{ID: 2, X: 50, Y: 0, W: 50, H: 20},
		{ID: 3, X: 50, Y: 20, W: 50, H: 20},
	}
	if !slices.Equal(rects, want) {
		t.Fatalf("rects = %+v, want %+v", rects, want)
	}
	if divs[0].Horizontal || divs[0].Pos != 50 || !divs[1].Horizontal || divs[1].Pos != 20 {
		t.Fatalf("divs = %+v", divs)
	}

	if got := root.Navigate(1, NavRight, 100, 40); got != 2 && got != 3 {
		t.Fatalf("nav right from 1 = %d", got)
	}
	if got := root.Navigate(2, NavDown, 100, 40); got != 3 {
		t.Fatalf("nav down from 2 = %d, want 3", got)
	}
	if got := root.Navigate(3, NavUp, 100, 40); got != 2 {
		t.Fatalf("nav up from 3 = %d, want 2", got)
	}
	if got := root.Navigate(3, NavLeft, 100, 40); got != 1 {
		t.Fatalf("nav left from 3 = %d, want 1", got)
	}
	if got := root.Navigate(1, NavLeft, 100, 40); got != 1 {
		t.Fatalf("nav left from 1 = %d, want 1", got)
	}
}

func TestSplitMutationsAndSpecRoundTrip(t *testing.T) {
	root := NewLeaf(1, "gitt", []string{"-w", "work"}, "/repo")
	root.SplitPane(1, SplitRow, NewLeaf(2, "rss", nil, ""))
	root.SplitPane(2, SplitCol, NewLeaf(3, "weather", nil, ""))

	if !root.Resize(1, SplitRow, 0.1) {
		t.Fatal("resize failed")
	}
	if root.Ratio < 0.59 || root.Ratio > 0.61 {
		t.Fatalf("ratio = %v, want ~0.6", root.Ratio)
	}
	// Clamping.
	root.SetRatio(0.99)
	if root.Ratio != maxRatio {
		t.Fatalf("clamped ratio = %v, want %v", root.Ratio, maxRatio)
	}

	// Swap keeps IDs intact on their swapped positions.
	if !root.Swap(1, 3) {
		t.Fatal("swap failed")
	}
	if root.First.ID != 3 || root.First.Tool != "weather" {
		t.Fatalf("after swap First = %+v", root.First)
	}
	if root.Second.Second.ID != 1 || root.Second.Second.Tool != "gitt" {
		t.Fatalf("after swap Second.Second = %+v", root.Second.Second)
	}

	// Rotate flips parent of 1 (Second) from SplitCol to SplitRow.
	if !root.Rotate(1) || root.Second.Split != SplitRow {
		t.Fatalf("after rotate Second.Split = %q", root.Second.Split)
	}

	// Spec round-trip.
	spec := root.ToSpec()
	next := 10
	rebuilt := FromSpec(spec, &next)
	leaves := rebuilt.Leaves()
	if len(leaves) != 3 || leaves[0].ID != 10 || leaves[1].ID != 11 || leaves[2].ID != 12 {
		t.Fatalf("rebuilt leaves = %+v", leaves)
	}
	if leaves[2].Tool != "gitt" || !slices.Equal(leaves[2].Args, []string{"-w", "work"}) || leaves[2].Dir != "/repo" {
		t.Fatalf("rebuilt leaf 2 = %+v", leaves[2])
	}

	// ClosePane promotes sibling.
	var focus int
	var ok bool
	root, focus, ok = ClosePane(root, 1)
	if !ok || focus != 2 || len(root.Leaves()) != 2 {
		t.Fatalf("after close 1: focus=%d leaves=%d", focus, len(root.Leaves()))
	}
	root, focus, ok = ClosePane(root, 2)
	if !ok || focus != 3 || !root.IsLeaf() {
		t.Fatalf("after close 2: focus=%d root=%+v", focus, root)
	}
	root, _, ok = ClosePane(root, 3)
	if !ok || root != nil {
		t.Fatalf("after close last: root=%+v ok=%v", root, ok)
	}
}

func TestConfigLayouts(t *testing.T) {
	var c Config
	c.UpsertLayout(Layout{Name: "Morning", Description: "Daily"})
	c.UpsertLayout(Layout{Name: "morning", Description: "Updated"})
	if len(c.Layouts) != 1 || c.Layouts[0].Description != "Updated" {
		t.Fatalf("layouts = %+v", c.Layouts)
	}
	if l, ok := FindLayout(c, "MORNING"); !ok || l.Description != "Updated" {
		t.Fatalf("FindLayout = (%+v, %v)", l, ok)
	}
	if !c.RemoveLayout("morning") || c.RemoveLayout("nope") || len(c.Layouts) != 0 {
		t.Fatalf("after remove = %+v", c.Layouts)
	}
}
