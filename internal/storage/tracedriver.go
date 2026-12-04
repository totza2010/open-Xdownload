package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"sync"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/perf"
)

// tracedDriverName wraps the SQLite driver so that every query is timed (perf.ObserveQuery):
// a slow page can then say whether it waited on the database and on which query.
const tracedDriverName = "sqlite-traced"

var registerTracedDriver sync.Once

func sqliteDriverName() string {
	registerTracedDriver.Do(func() {
		probe, err := sql.Open("sqlite", "")
		if err != nil {
			return
		}
		base := probe.Driver()
		_ = probe.Close()
		sql.Register(tracedDriverName, tracedDriver{base})
	})
	return tracedDriverName
}

type tracedDriver struct{ base driver.Driver }

func (d tracedDriver) Open(name string) (driver.Conn, error) {
	conn, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return &tracedConn{conn}, nil
}

type tracedConn struct{ conn driver.Conn }

func (c *tracedConn) Prepare(query string) (driver.Stmt, error) { return c.conn.Prepare(query) }
func (c *tracedConn) Close() error                              { return c.conn.Close() }

//nolint:staticcheck // driver.Conn requires Begin.
func (c *tracedConn) Begin() (driver.Tx, error) { return c.conn.Begin() } //nolint:staticcheck

func (c *tracedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	start := time.Now()
	var tx driver.Tx
	var err error
	if begin, ok := c.conn.(driver.ConnBeginTx); ok {
		tx, err = begin.BeginTx(ctx, opts)
	} else {
		tx, err = c.conn.Begin() //nolint:staticcheck
	}
	// With _txlock=immediate, BEGIN waits for the write lock: worth seeing.
	perf.ObserveQuery(ctx, "BEGIN", time.Since(start), err)
	return tx, err
}

func (c *tracedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if prepare, ok := c.conn.(driver.ConnPrepareContext); ok {
		return prepare.PrepareContext(ctx, query)
	}
	return c.conn.Prepare(query)
}

func (c *tracedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	exec, ok := c.conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	result, err := exec.ExecContext(ctx, query, args)
	if err != driver.ErrSkip {
		perf.ObserveQuery(ctx, query, time.Since(start), err)
	}
	return result, err
}

func (c *tracedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	queryer, ok := c.conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	rows, err := queryer.QueryContext(ctx, query, args)
	if err != nil {
		if err != driver.ErrSkip {
			perf.ObserveQuery(ctx, query, time.Since(start), err)
		}
		return rows, err
	}
	// SQLite does most of the work while rows are read, so the query ends when they close.
	return &tracedRows{Rows: rows, ctx: ctx, query: query, start: start}, nil
}

func (c *tracedConn) Ping(ctx context.Context) error {
	if pinger, ok := c.conn.(driver.Pinger); ok {
		return pinger.Ping(ctx)
	}
	return nil
}

func (c *tracedConn) ResetSession(ctx context.Context) error {
	if resetter, ok := c.conn.(driver.SessionResetter); ok {
		return resetter.ResetSession(ctx)
	}
	return nil
}

func (c *tracedConn) IsValid() bool {
	if validator, ok := c.conn.(driver.Validator); ok {
		return validator.IsValid()
	}
	return true
}

func (c *tracedConn) CheckNamedValue(value *driver.NamedValue) error {
	if checker, ok := c.conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(value)
	}
	return driver.ErrSkip
}

type tracedRows struct {
	driver.Rows
	ctx    context.Context
	query  string
	start  time.Time
	closed bool
}

func (r *tracedRows) Close() error {
	err := r.Rows.Close()
	if !r.closed {
		r.closed = true
		perf.ObserveQuery(r.ctx, r.query, time.Since(r.start), nil)
	}
	return err
}

func (r *tracedRows) HasNextResultSet() bool {
	if next, ok := r.Rows.(driver.RowsNextResultSet); ok {
		return next.HasNextResultSet()
	}
	return false
}

func (r *tracedRows) NextResultSet() error {
	if next, ok := r.Rows.(driver.RowsNextResultSet); ok {
		return next.NextResultSet()
	}
	return io.EOF
}

// DBStats reports the connection pool, for the request log: a request that waited for a
// free connection shows up in WaitCount and WaitDuration.
func (s *Store) DBStats() sql.DBStats {
	return s.db.Stats()
}
