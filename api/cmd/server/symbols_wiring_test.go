package main

import (
	"testing"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/serenaclient"
)

// Without a Serena configuration the repository code service must see a nil
// interface: a typed nil *serenaclient.Client would pass its nil check and
// call a client that is not there.
func TestSymbolsClient_UnconfiguredIsANilInterface(t *testing.T) {
	if got := symbolsClient(nil); got != nil {
		t.Errorf("symbolsClient(nil) = %#v, want a nil interface", got)
	}
}

func TestSymbolsClient_ConfiguredIsAClient(t *testing.T) {
	got := symbolsClient(&config.Serena{URL: "http://serena:8000", Token: "secret"})
	if _, ok := got.(*serenaclient.Client); !ok {
		t.Errorf("symbolsClient(cfg) = %T, want *serenaclient.Client", got)
	}
}
