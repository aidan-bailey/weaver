// Package serverlog is the capture side of the server activity log: the sinks
// entries are handed to and the non-blocking pipeline that batches them.
package serverlog

import (
	"context"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LogSink is where capture hands entries. Postgres and NATS implement it; a
// later destination is one more implementation. The pipeline reuses the
// batch's backing array once Write returns, so a sink must not keep entries,
// or pointers into it, past its return: it encodes or copies what it needs
// before it returns.
type LogSink interface {
	Write(ctx context.Context, entries []model.ServerLogEntry) error
}

// EntryResolver fills in what capture left out. It must not return an error:
// what it cannot find stays empty.
type EntryResolver interface {
	Resolve(ctx context.Context, entries []model.ServerLogEntry)
}

// The reasons a pipeline reports a drop with. They are the fixed label values
// of the server_log_dropped_total counter.
const (
	DropBufferFull    = "buffer_full"
	DropPublishFailed = "publish_failed"
	DropWriteFailed   = "write_failed"
)
