package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// onPath adds dest to the user's PATH in the registry, written directly:
// setx cuts values at 1024 characters. Terminals opened afterwards see it.
func onPath(dest string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("user PATH: %w", err)
	}
	defer k.Close()
	cur, kind, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("user PATH: %w", err)
	}
	want := strings.ToLower(filepath.Clean(dest))
	for _, p := range filepath.SplitList(cur) {
		if p != "" && strings.ToLower(filepath.Clean(p)) == want {
			return nil
		}
	}
	next := dest
	if cur = strings.TrimRight(cur, ";"); cur != "" {
		next = cur + ";" + dest
	}
	if kind == registry.SZ {
		err = k.SetStringValue("Path", next)
	} else {
		err = k.SetExpandStringValue("Path", next)
	}
	if err != nil {
		return fmt.Errorf("user PATH: %w", err)
	}
	announce()
	fmt.Println("added", dest, "to your PATH; open a new terminal to use it")
	return nil
}

// announce tells running programs (Explorer, Windows Terminal) that the
// environment changed, so terminals they open get the new PATH.
func announce() {
	env, _ := syscall.UTF16PtrFromString("Environment")
	const hwndBroadcast, wmSettingChange, smtoAbortIfHung = 0xffff, 0x1a, 0x2
	windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(
		hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(env)), smtoAbortIfHung, 5000, 0)
}
