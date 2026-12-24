package main

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"testing"
)

// This opt-in, test-only endpoint runs the actual reference issuer handler,
// not a fake grant provider. It does NOT certify media readiness, and it
// cannot connect to a real SFU or APGIC production endpoint.
func TestLocalDutyReferenceIssuer(t *testing.T) {
	if os.Getenv("APGIC_R6_TEST_REFERENCE_RUN") != "1" {
		t.Skip("explicit isolated reference issuer harness only")
	}
	c, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("local reference issuer must listen on loopback")
	}
	for _, endpoint := range []string{c.PublicOrigin, c.MediaWebSocketURL, c.APGICWebhookURL} {
		u, err := url.Parse(endpoint)
		if err != nil || u.Hostname() != "127.0.0.1" {
			t.Fatal("local reference issuer cannot target an external host")
		}
	}
	release, err := lockProviderState(c.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	s := newReferenceService(c)
	server := &http.Server{Addr: c.Listen, Handler: s.handler()}
	t.Fatal(server.ListenAndServeTLS(os.Getenv("APGIC_R6_TEST_REFERENCE_CERT_FILE"), os.Getenv("APGIC_R6_TEST_REFERENCE_KEY_FILE")))
}
