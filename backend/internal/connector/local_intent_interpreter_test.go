package connector

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type intentTestTransport func(*http.Request) (*http.Response, error)

func (f intentTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestLocalIntentInterpreterProtocol(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		ok   bool
	}{
		{"valid", `{"done":true,"response":"{\"topics\":[\"sleep\"]}"}`, true},
		{"unknown topic", `{"done":true,"response":"{\"topics\":[\"invented\"]}"}`, false},
		{"diagnosis", `{"done":true,"response":"{\"topics\":[\"sleep\"],\"diagnosis\":\"x\"}"}`, false},
		{"incomplete", `{"done":false,"response":"{\"topics\":[\"sleep\"]}"}`, false},
		{"abstain", `{"done":true,"response":"{\"topics\":[]}"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewLocalIntentInterpreter("local-model:1b")
			if err != nil {
				t.Fatal(err)
			}
			p.client.Transport = intentTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "http://127.0.0.1:11434/api/generate" || r.Method != http.MethodPost {
					t.Fatalf("unexpected endpoint: %s", r.URL)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["model"] != "local-model:1b" || body["stream"] != false {
					t.Fatal("invalid inference request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})
			_, err = p.Topics(context.Background(), "Не могу отдохнуть ночью", []string{"sleep", "career"})
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}
