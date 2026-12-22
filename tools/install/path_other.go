//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func onPath(dest string) error {
	if slices.Contains(filepath.SplitList(os.Getenv("PATH")), dest) {
		return nil
	}
	return fmt.Errorf("%s is not on PATH; add it in your shell's profile", dest)
}
