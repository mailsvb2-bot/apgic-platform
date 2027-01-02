package runtimepostgres

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The original signed consultation fixture remains the sole state producer.
// This helper keeps real owner pages open across that fixture's canonical
// provider completion; it does not expose a test mutation endpoint.
func startConfirmedBookingForegroundProbe(t *testing.T, api http.Handler, booking, ownerCookie string) func() {
	t.Helper()
	server := httptest.NewServer(api)
	barrier := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	fixture, _ := json.Marshal(map[string]string{"booking": booking, "ownerCookie": ownerCookie})
	harness, err := filepath.Abs("../../../apps/web/e2e/booking-confirmed-foreground-real.mjs")
	if err != nil {
		cancel()
		server.Close()
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "APGIC_BOOKING_FOREGROUND_ORIGIN="+server.URL, "APGIC_BOOKING_FOREGROUND_FIXTURE="+string(fixture), "APGIC_BOOKING_FOREGROUND_BARRIER="+barrier)
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() { data, err := cmd.CombinedOutput(); done <- result{data, err} }()
	finished := false
	t.Cleanup(func() {
		if !finished {
			_ = os.WriteFile(filepath.Join(barrier, "cancelled"), []byte("cancelled"), 0600)
			select {
			case r := <-done:
				t.Logf("foreground probe stopped: %v %s", r.err, r.data)
			case <-time.After(5 * time.Second):
				cancel()
				r := <-done
				t.Logf("foreground probe cancelled: %v %s", r.err, r.data)
			}
		}
		cancel()
		server.Close()
	})
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			finished = true
			t.Fatalf("confirmed booking foreground before completion: %v %s", r.err, r.data)
		case <-timer.C:
			t.Fatal("confirmed booking foreground baseline timed out")
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(barrier, "ready")); err == nil {
				return func() {
					t.Helper()
					if err := os.WriteFile(filepath.Join(barrier, "completed"), []byte("completed"), 0600); err != nil {
						t.Fatal(err)
					}
					r := <-done
					finished = true
					if r.err != nil {
						t.Fatalf("confirmed booking foreground after completion: %v %s", r.err, r.data)
					}
					t.Logf("%s", r.data)
				}
			}
		}
	}
}
