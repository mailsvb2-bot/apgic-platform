package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/eventspine"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/workercycle"
)

const (
	defaultBatchSize    = 100
	defaultPollInterval = time.Second
)

func main() {
	batchSize, pollInterval, err := workerSettings()
	if err != nil {
		log.Fatalf("APGIC outbox worker configuration failed: %v", err)
	}
	storage, err := runtimepostgres.Open(context.Background(), os.Getenv("APGIC_DATABASE_URL"))
	if err != nil {
		log.Fatalf("APGIC outbox PostgreSQL readiness failed: %v", err)
	}
	defer storage.Close()

	httpClient, err := gatewayHTTPClient(os.Getenv("APGIC_EVENT_GATEWAY_URL"), os.Getenv("APGIC_EVENT_GATEWAY_DIAL_ADDR"))
	if err != nil {
		log.Fatalf("APGIC gateway dial configuration failed: %v", err)
	}
	deliverer, err := eventspine.NewHTTPDeliverer(
		os.Getenv("APGIC_EVENT_GATEWAY_URL"),
		os.Getenv("APGIC_EVENT_GATEWAY_PRINCIPAL_ID"),
		os.Getenv("APGIC_EVENT_GATEWAY_CREDENTIAL"),
		httpClient,
	)
	if err != nil {
		log.Fatalf("APGIC outbox event gateway configuration failed: %v", err)
	}

	calendar, err := configuredCalendarRuntime(time.Now().UTC())
	if err != nil {
		log.Fatalf("APGIC calendar configuration failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	log.Printf("APGIC outbox worker started batch=%d poll=%s", batchSize, pollInterval)

	mailProvider := os.Getenv("APGIC_WAITLIST_EMAIL_PROVIDER_ID")
	mailSender := httpapi.NewWaitlistEmailSender(os.Getenv("APGIC_SMTP_ADDRESS"), os.Getenv("APGIC_SMTP_USERNAME"), os.Getenv("APGIC_SMTP_PASSWORD"), os.Getenv("APGIC_SMTP_FROM"))
	var loops workercycle.Group
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		if mailProvider == "" || mailSender == nil {
			recordObservation(ctx, storage, "waitlist-email", 0, nil, true)
			return
		}
		count, err := storage.DeliverWaitlistEmail(ctx, mailProvider, batchSize, mailSender)
		recordObservation(ctx, storage, "waitlist-email", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Print("APGIC waitlist email cycle incomplete")
		}
	})
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		cycleCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		count, err := storage.CollectMarketLiquidity(cycleCtx)
		recordObservation(ctx, storage, "market-liquidity", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC market liquidity collection failed: %v", err)
		}
	})
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		cycleCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		count, err := storage.QueueWaitlistAvailability(cycleCtx, batchSize)
		recordObservation(ctx, storage, "waitlist-availability", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC waitlist availability cycle failed: %v", err)
		}
	})
	loops.Start(ctx, pollInterval, func(ctx context.Context) {
		if os.Getenv("APGIC_LIVE_EVENTS_ENABLED") != "1" {
			recordObservation(ctx, storage, "live-reminders", 0, nil, true)
			return
		}
		queued, err := storage.QueueDueLiveReminders(ctx, time.Now().UTC(), batchSize)
		recordObservation(ctx, storage, "live-reminders", queued, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("R9 live reminder enqueue failed: queued=%d error=%v", queued, err)
		}
	})
	loops.Start(ctx, pollInterval, func(ctx context.Context) {
		delivered, err := storage.DeliverPendingOutbox(ctx, batchSize, deliverer.Deliver)
		recordObservation(ctx, storage, "outbox", delivered, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC outbox delivery cycle incomplete: delivered=%d error=%v", delivered, err)
		}
	})
	loops.Start(ctx, pollInterval, func(ctx context.Context) {
		if calendar == nil {
			recordObservation(ctx, storage, "calendar", 0, nil, true)
			return
		}
		synced, err := calendar.deliver(ctx, storage, batchSize)
		recordObservation(ctx, storage, "calendar", synced, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC calendar delivery incomplete: synced=%d error=%v", synced, err)
		}
	})
	loops.Wait()
	log.Printf("APGIC outbox worker stopped")
}

func workerSettings() (int, time.Duration, error) {
	batchSize := defaultBatchSize
	if raw := strings.TrimSpace(os.Getenv("APGIC_OUTBOX_BATCH_SIZE")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 || value > 1000 {
			return 0, 0, fmt.Errorf("APGIC_OUTBOX_BATCH_SIZE must be within 1..1000")
		}
		batchSize = value
	}
	poll := defaultPollInterval
	if raw := strings.TrimSpace(os.Getenv("APGIC_OUTBOX_POLL_INTERVAL_MS")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 100 || value > 60000 {
			return 0, 0, fmt.Errorf("APGIC_OUTBOX_POLL_INTERVAL_MS must be within 100..60000")
		}
		poll = time.Duration(value) * time.Millisecond
	}
	return batchSize, poll, nil
}

// gatewayHTTPClient routes a named HTTPS gateway to a loopback listener without
// changing the URL authority, HTTP Host header, TLS SNI or certificate validation.
// This avoids host-wide /etc/hosts overrides on a dedicated staging VPS.
func gatewayHTTPClient(endpoint, localDial string) (*http.Client, error) {
	if localDial == "" {
		return &http.Client{Timeout: 10 * time.Second}, nil
	}
	host, port, err := net.SplitHostPort(localDial)
	if err != nil || port != "443" || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return nil, fmt.Errorf("APGIC_EVENT_GATEWAY_DIAL_ADDR must be a loopback IP on port 443")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Port() != "" {
		return nil, fmt.Errorf("loopback gateway requires a named HTTPS URL without a custom port")
	}
	targetHost := net.JoinHostPort(u.Hostname(), "443")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" || !strings.EqualFold(addr, targetHost) {
			return nil, fmt.Errorf("blocked unexpected gateway dial: %s", addr)
		}
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", localDial)
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: transport}, nil
}

func recordObservation(ctx context.Context, storage *runtimepostgres.Checker, component string, processed int, cycleErr error, disabled bool) {
	status := "OK"
	if disabled {
		status = "DISABLED"
	} else if cycleErr != nil {
		status = "ERROR"
	}
	if err := storage.RecordWorkerObservation(ctx, component, status, processed); err != nil && ctx.Err() == nil {
		log.Printf("APGIC worker observation unavailable: component=%s", component)
	}
}
