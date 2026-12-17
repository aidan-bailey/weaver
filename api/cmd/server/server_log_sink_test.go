package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serverlog"
)

// repoSink stands in for the Postgres repository. Its field keeps it from
// being zero-size, whose pointers Go may compare equal to any other.
type repoSink struct{ name string }

func (*repoSink) Write(context.Context, []model.ServerLogEntry) error { return nil }

// fakeJetStream is a JetStream context that is never called: choosing a sink
// only hands it to the NATS sink and the queue.
type fakeJetStream struct{ nats.JetStreamContext }

var sinkTestLimits = serverlog.StreamLimits{MaxBytes: 1 << 20, MaxAge: time.Hour}

func noDrops(string, int) {}

func TestChooseServerLogSink_NoConnectionWritesDirectly(t *testing.T) {
	repo := &repoSink{name: "repo"}
	openJS := func(*nats.Conn) (nats.JetStreamContext, error) {
		t.Error("JetStream was opened without a connection")
		return nil, errors.New("no connection")
	}

	sink, reason, queue, direct := chooseServerLogSink(nil, openJS, repo, sinkTestLimits, noDrops, zerolog.Nop())
	if sink != repo || reason != serverlog.DropWriteFailed || queue != nil || !direct {
		t.Errorf("chooseServerLogSink(nil conn) = %T, %q, %v, %v; want the repository, %q, no queue, direct",
			sink, reason, queue, direct, serverlog.DropWriteFailed)
	}
}

func TestChooseServerLogSink_JetStreamErrorWritesDirectly(t *testing.T) {
	logs := &syncBuffer{}
	repo := &repoSink{name: "repo"}
	openJS := func(*nats.Conn) (nats.JetStreamContext, error) { return nil, errors.New("jetstream not enabled") }

	sink, reason, queue, direct := chooseServerLogSink(&nats.Conn{}, openJS, repo, sinkTestLimits, noDrops, zerolog.New(logs))
	if sink != repo || reason != serverlog.DropWriteFailed || queue != nil || !direct {
		t.Errorf("chooseServerLogSink(JetStream error) = %T, %q, %v, %v; want the repository, %q, no queue, direct",
			sink, reason, queue, direct, serverlog.DropWriteFailed)
	}
	if out := logs.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "jetstream not enabled") {
		t.Errorf("log = %q, want a warning carrying the JetStream error", out)
	}
}

func TestChooseServerLogSink_JetStreamPublishesToTheStream(t *testing.T) {
	conn := &nats.Conn{}
	var openedOn *nats.Conn
	openJS := func(nc *nats.Conn) (nats.JetStreamContext, error) {
		openedOn = nc
		return fakeJetStream{}, nil
	}

	sink, reason, queue, direct := chooseServerLogSink(conn, openJS, &repoSink{name: "repo"}, sinkTestLimits, noDrops, zerolog.Nop())
	if openedOn != conn {
		t.Error("JetStream was not opened on the connection given")
	}
	if _, ok := sink.(*serverlog.NATSSink); !ok {
		t.Errorf("sink = %T, want *serverlog.NATSSink", sink)
	}
	if _, ok := queue.(*serverlog.Queue); !ok {
		t.Errorf("queue = %T, want *serverlog.Queue", queue)
	}
	if reason != serverlog.DropPublishFailed || direct {
		t.Errorf("reason, direct = %q, %v; want %q, false", reason, direct, serverlog.DropPublishFailed)
	}
}
