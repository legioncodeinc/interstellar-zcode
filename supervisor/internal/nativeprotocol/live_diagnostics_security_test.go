package nativeprotocol

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"testing"
)

func TestLiveDiagnosticPathsRejectDynamicNativeKeys(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	defer func() {
		os.Stdout = original
		_ = reader.Close()
		_ = writer.Close()
	}()
	payload := json.RawMessage(`{"settings":{"model":{"current":{"providerId":"synthetic","sensitive-looking-native-key":"synthetic-value"}}}}`)
	logLiveJSONPaths("SYNTHETIC_DIAGNOSTIC", payload)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdout = original
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(output, []byte("sensitive-looking-native-key")) || bytes.Contains(output, []byte("synthetic-value")) {
		t.Fatalf("dynamic native key or value reached diagnostic output: %s", output)
	}
	if !bytes.Contains(output, []byte("path=$.settings.model.current,type=object,fields=2")) {
		t.Fatalf("allowlisted protocol shape missing from diagnostic output: %s", output)
	}
}
