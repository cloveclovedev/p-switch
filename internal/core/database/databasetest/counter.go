package databasetest

import (
	"context"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
)

// QueryCounter is a pgx.QueryTracer that counts the queries that the
// database receives. Pass it to database.OpenTraced.
type QueryCounter struct {
	n atomic.Int64
}

// Count returns the number of queries so far.
func (c *QueryCounter) Count() int64 {
	return c.n.Load()
}

// TraceQueryStart counts one query.
func (c *QueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

// TraceQueryEnd does nothing.
func (c *QueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
