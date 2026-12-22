// Package dbtest gives tests a PostgreSQL: the one TUI_TEST_PG names, else
// an embedded one, its binaries downloaded once into the user cache.
package dbtest

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// URL is the server's address, password included; set by Main.
var URL string

// Main starts the server, runs the tests and stops it: a package's TestMain.
func Main(m *testing.M) {
	URL = os.Getenv("TUI_TEST_PG")
	if URL != "" {
		os.Exit(m.Run())
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	run, err := os.MkdirTemp("", "tuipg")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	pg := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Port(uint32(port)).
		Password("s3cr:t@pw").
		CachePath(filepath.Join(cache, "tui-embedded-postgres")).
		RuntimePath(run).
		Logger(nil))
	if err := pg.Start(); err != nil {
		fmt.Println("embedded postgres:", err)
		os.RemoveAll(run)
		os.Exit(1)
	}
	URL = fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/postgres?sslmode=disable", "s3cr%3At%40pw", port)
	code := m.Run()
	pg.Stop()
	os.RemoveAll(run)
	os.Exit(code)
}
