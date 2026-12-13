package runtimepostgres

import (
	"encoding/json"
	"testing"
)

func TestCanonicalConnectorPayloadPreservesLargeInteger(t *testing.T) {
	got, err := canonicalConnectorPayload(json.RawMessage(`{"sequence":9007199254740993,"amount":42}`))
	if err != nil || string(got) != `{"amount":42,"sequence":9007199254740993}` {
		t.Fatalf("precision lost: %s %v", got, err)
	}
	if _, err := canonicalConnectorPayload(json.RawMessage(`{} {}`)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
}
