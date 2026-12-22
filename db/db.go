// Package db talks to PostgreSQL for cmd/db: saved connections, read-only
// sessions and the catalogue queries the schema browser shows.
package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v3"
)

// Conn is a saved connection. The password is kept here in plain text (the
// user's choice); the app shows it masked and keeps it out of errors.
type Conn struct {
	Name     string `yaml:"name"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port,omitempty"`
	Database string `yaml:"database"` // the one connected to first; the tree lists all
	User     string `yaml:"user"`
	Password string `yaml:"password,omitempty"`
	SSLMode  string `yaml:"sslmode,omitempty"`
}

// Config is db.yaml in the user config folder.
type Config struct {
	// Timeout is the statement timeout for every session; 0 is 30 s.
	Timeout     time.Duration `yaml:"timeout,omitempty"`
	Connections []Conn        `yaml:"connections"`
}

func (c Config) StatementTimeout() time.Duration {
	if c.Timeout <= 0 {
		return 30 * time.Second
	}
	return c.Timeout
}

func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save writes the file readable by the user only (on Unix; on Windows the
// profile folder's ACL is what protects it).
func (c Config) Save(path string) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ParseURL reads a postgres:// (or postgresql://) URL into a connection.
func ParseURL(name, s string) (Conn, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return Conn{}, errors.New("not a postgres:// URL")
	}
	c := Conn{Name: name, Host: u.Hostname(), Database: strings.TrimPrefix(u.Path, "/"), SSLMode: u.Query().Get("sslmode")}
	if p := u.Port(); p != "" {
		if c.Port, err = strconv.Atoi(p); err != nil {
			return Conn{}, fmt.Errorf("port %q is not a number", p)
		}
	}
	if u.User != nil {
		c.User = u.User.Username()
		c.Password, _ = u.User.Password()
	}
	if c.Host == "" {
		c.Host = "localhost"
	}
	if c.Name == "" {
		c.Name = c.Database + "@" + c.Host
	}
	return c, nil
}

// URL is the connection as a URL, the password left out unless withPassword.
func (c Conn) URL(withPassword bool) string {
	u := url.URL{Scheme: "postgres", Host: c.Host, Path: "/" + c.Database}
	if c.Port != 0 {
		u.Host = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	}
	switch {
	case withPassword && c.Password != "":
		u.User = url.UserPassword(c.User, c.Password)
	case c.User != "":
		u.User = url.User(c.User)
	}
	if c.SSLMode != "" {
		u.RawQuery = "sslmode=" + url.QueryEscape(c.SSLMode)
	}
	return u.String()
}

// Session is an open connection pool, read-only unless Writes was asked for.
type Session struct {
	pool *pgxpool.Pool
	conn Conn
	q    queryConn
}

// Open connects and checks the server answers. Every session starts
// read-only, with the statement timeout set. A connection naming no
// database goes to postgres, the maintenance one every server has (libpq
// would take the user's name, which rarely exists).
func Open(ctx context.Context, c Conn, timeout time.Duration) (*Session, error) {
	if c.Database == "" {
		c.Database = "postgres"
	}
	cfg, err := pgxpool.ParseConfig(c.URL(true))
	if err != nil {
		return nil, scrub(c, err)
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	// pgx's default on a cancelled context only drops the connection, and
	// Postgres runs the query on until it next writes to the socket. This
	// asks the server to stop it, and keeps the connection.
	cfg.ConnConfig.BuildContextWatcherHandler = func(pc *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: pc, DeadlineDelay: 3 * time.Second}
	}
	sess := &Session{conn: c}
	cfg.ConnConfig.OnNotice = sess.notice
	rp := cfg.ConnConfig.RuntimeParams
	rp["application_name"] = "tui db"
	rp["default_transaction_read_only"] = "on"
	rp["statement_timeout"] = strconv.FormatInt(timeout.Milliseconds(), 10)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, scrub(c, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, scrub(c, err)
	}
	sess.pool = pool
	return sess, nil
}

// Close ends the session; a query running on it fails.
func (s *Session) Close() {
	s.q.mu.Lock()
	if s.q.conn != nil {
		s.q.conn.Release()
		s.q.conn = nil
	}
	s.q.mu.Unlock()
	s.pool.Close()
}

// scrub keeps the password out of an error: drivers quote connection
// strings in theirs.
func scrub(c Conn, err error) error {
	if _, server := PgError(err); err == nil || c.Password == "" || server {
		return err // the server's own errors are kept whole, for their position
	}
	msg := err.Error()
	for _, p := range []string{c.Password, url.QueryEscape(c.Password), url.PathEscape(c.Password)} {
		msg = strings.ReplaceAll(msg, p, "•••")
	}
	return errors.New(msg)
}

func (s *Session) err(err error) error { return scrub(s.conn, err) }
