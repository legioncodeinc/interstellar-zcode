package nativeprotocol

import (
	"context"
	"encoding/json"
	"testing"
)

func TestProviderRegistryFailureRemainsRecoverable(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "provider/refreshRegistry")
		if err != nil {
			done <- err
			return
		}
		done <- server.writeMessage(json.RawMessage(`{"id":` + request.id.raw + `,"error":{"code":-32000,"message":"Registry unavailable"}}`))
	}()
	_, err := connection.Send(context.Background(), SendRequest{SessionID: "sess_coop", Content: "private", ModelSelection: ModelSelection{ProviderID: "provider", ModelID: "model"}, ProviderRefreshReason: "route"})
	if errorCode(err) != CodeRuntimeNotReady {
		t.Fatalf("registry failure code = %v", err)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}
