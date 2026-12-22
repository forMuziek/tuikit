package db

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cell is a value as Postgres writes it in text.
type Cell struct {
	Text string
	Null bool
}

// Result is one statement's outcome: its command tag, and the rows when it
// returned any.
type Result struct {
	Tag     string
	Columns []string
	Numeric []bool // right-aligned: numbers
	Rows    [][]Cell
	// Cut says the rows went on past the limit: the query was stopped there,
	// and statements after it did not run.
	Cut bool
}

// numeric are the type OIDs of int2, int4, int8, oid, float4, float8,
// numeric and money.
var numeric = map[uint32]bool{21: true, 23: true, 20: true, 26: true, 700: true, 701: true, 1700: true, 790: true}

// ErrCut ends a run whose rows went past the limit; the results so far are
// returned with it.
var ErrCut = errors.New("stopped at the row limit")

// queryConn is the connection the user's SQL runs on, held for the session:
// what they SET or BEGIN stays with it and never reaches the browser's.
type queryConn struct {
	mu   sync.Mutex
	conn *pgxpool.Conn

	// What the server said while the user's SQL ran (RAISE, and its own
	// warnings), in order. Notices arrive for every pooled connection, so
	// only the query connection's, while collecting, are kept.
	noticeMu   sync.Mutex
	collecting *pgconn.PgConn
	notices    []Notice
}

// Notice is a message Postgres sent besides results: a RAISE NOTICE,
// WARNING or INFO, or its own (a skipped DROP IF EXISTS, a BEGIN inside a
// transaction).
type Notice struct {
	Severity, Message, Detail, Hint string
	Where                           string // the function and line that raised it
}

// MaxNotices bounds what one run keeps: a RAISE in a loop can send
// millions.
const MaxNotices = 1000

func (s *Session) notice(pc *pgconn.PgConn, n *pgconn.Notice) {
	s.q.noticeMu.Lock()
	defer s.q.noticeMu.Unlock()
	if pc != s.q.collecting {
		return
	}
	if len(s.q.notices) < MaxNotices {
		s.q.notices = append(s.q.notices, Notice{n.Severity, n.Message, n.Detail, n.Hint, n.Where})
	}
}

func (s *Session) collect(pc *pgconn.PgConn) {
	s.q.noticeMu.Lock()
	s.q.collecting = pc
	if pc != nil {
		s.q.notices = nil
	}
	s.q.noticeMu.Unlock()
}

// Notices are what the server said during the last run, MaxNotices at most.
func (s *Session) Notices() []Notice {
	s.q.noticeMu.Lock()
	defer s.q.noticeMu.Unlock()
	return s.q.notices
}

// Mode is how a run may change the database.
type Mode int

const (
	ReadOnly Mode = iota
	// Writes commits each statement as it runs.
	Writes
	// Manual writes inside a transaction, opened before the run when none
	// is: nothing is kept until COMMIT.
	Manual
)

// Run runs sql, one or more statements, on the session's query connection,
// as mode allows. Up to limit rows of each result are kept; past
// that the query is cancelled. An error from Postgres is a *pgconn.PgError,
// its Position counting characters of sql from 1.
func (s *Session) Run(ctx context.Context, sql string, mode Mode, limit int) ([]Result, error) {
	s.q.mu.Lock()
	defer s.q.mu.Unlock()
	if s.q.conn != nil && s.q.conn.Conn().IsClosed() {
		s.q.conn.Release()
		s.q.conn = nil
	}
	if s.q.conn == nil {
		c, err := s.pool.Acquire(ctx)
		if err != nil {
			return nil, s.err(err)
		}
		s.q.conn = c
	}
	pg := s.q.conn.Conn().PgConn()
	ro := "on"
	if mode != ReadOnly {
		ro = "off"
	}
	// In a failed transaction every statement but ROLLBACK is refused, this
	// one too, and it would not matter: nothing can write there.
	if pg.TxStatus() != 'E' {
		if _, err := pg.Exec(ctx, "set default_transaction_read_only = "+ro).ReadAll(); err != nil {
			return nil, s.err(err)
		}
	}
	if mode == Manual && pg.TxStatus() == 'I' {
		if _, err := pg.Exec(ctx, "begin").ReadAll(); err != nil {
			return nil, s.err(err)
		}
	}
	return s.exec(ctx, pg, sql, limit)
}

// exec runs sql and reads its results, collecting notices meanwhile.
func (s *Session) exec(ctx context.Context, pg *pgconn.PgConn, sql string, limit int) ([]Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.collect(pg)
	defer s.collect(nil)
	var out []Result
	mrr := pg.Exec(ctx, sql)
	for mrr.NextResult() {
		rr := mrr.ResultReader()
		var r Result
		for _, fd := range rr.FieldDescriptions() {
			r.Columns = append(r.Columns, fd.Name)
			r.Numeric = append(r.Numeric, numeric[fd.DataTypeOID])
		}
		for rr.NextRow() {
			if len(r.Rows) == limit {
				r.Cut = true
				break
			}
			vals := rr.Values()
			row := make([]Cell, len(vals))
			for i, v := range vals {
				row[i] = Cell{Text: string(v), Null: v == nil}
			}
			r.Rows = append(r.Rows, row)
		}
		if r.Cut {
			// Reading on would fetch every row; the server is asked to stop.
			cancel()
			mrr.Close()
			return append(out, r), ErrCut
		}
		tag, err := rr.Close()
		if err != nil {
			mrr.Close()
			return out, s.err(err)
		}
		r.Tag = tag.String()
		out = append(out, r)
	}
	if err := mrr.Close(); err != nil {
		return out, s.err(err)
	}
	return out, nil
}

// Transaction is the state the last run left the query connection in: ""
// outside a transaction, "open" in one, "failed" in one an error aborted
// (only ROLLBACK gets out).
func (s *Session) Transaction() string {
	s.q.mu.Lock()
	defer s.q.mu.Unlock()
	if s.q.conn == nil || s.q.conn.Conn().IsClosed() {
		return ""
	}
	switch s.q.conn.Conn().PgConn().TxStatus() {
	case 'T':
		return "open"
	case 'E':
		return "failed"
	}
	return ""
}

// PgError is err as Postgres's own error, if it is one.
func PgError(err error) (*pgconn.PgError, bool) {
	var pe *pgconn.PgError
	ok := errors.As(err, &pe)
	return pe, ok
}
