package nativeprotocol

import (
	"context"
	"testing"
)

func TestConnectionHealthStopsReuseAfterClose(t *testing.T) {
	connection, _, serverSide := connectionPair(t, testConfig())
	if !connection.Healthy() {
		t.Fatal("new connection is already closed")
	}
	if err := connection.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if connection.Healthy() {
		t.Fatal("closed connection would be reused")
	}
	_ = serverSide.Close()
}
