package repo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary stands in for gitt as the askpass program.
func TestMain(m *testing.M) {
	if mark := os.Getenv(AskPassEnv); mark != "" {
		os.WriteFile(mark, []byte(strings.Join(os.Args[1:], " ")+"\n"), 0o600)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// A server that wants a password makes git ask through SSH_ASKPASS (no
// GIT_ASKPASS is set), the same path ssh's passphrase question takes.
func TestPromptError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	// Git for Windows' system config sets credential.helper=manager, which
	// would answer (or open a window) before askpass is asked.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_ASKPASS", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	AskPass = exe
	defer func() { AskPass = "" }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	_, err = Git(ctx, dir, "ls-remote", srv.URL+"/r.git")
	var pe *PromptError
	if !errors.As(err, &pe) {
		t.Fatalf("want a PromptError, got %v", err)
	}
	if !strings.HasPrefix(pe.Prompt, "Username for") || pe.Dir != dir || pe.Args[0] != "ls-remote" {
		t.Errorf("got %+v", pe)
	}
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "gitt-askpass-*"))
	for _, f := range left {
		if strings.Contains(f, "-"+strconv.Itoa(os.Getpid())+"-") {
			t.Errorf("%s left behind", f)
		}
	}

	AskPass = ""
	_, err = Git(ctx, dir, "ls-remote", srv.URL+"/r.git")
	if errors.As(err, &pe) || err == nil {
		t.Errorf("without AskPass: want a plain failure, got %v", err)
	}
}
