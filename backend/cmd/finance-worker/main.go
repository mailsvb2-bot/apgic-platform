// finance-worker runs the R4 non-custodial financial orchestration loop:
// it turns COMPLETED + captured consultations into provider-executed
// settlement instructions (delivered by the outbox worker through the
// connector gateway) and periodically reconciles provider statements against
// ledger-backed facts. It never executes, holds or moves money itself.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/workercycle"
)

const (
	defaultBatchSize         = 100
	defaultPollInterval      = 5 * time.Second
	defaultReconcileInterval = time.Hour
	reconciliationLookback   = 48 * time.Hour
)

type settings struct {
	batchSize         int
	pollInterval      time.Duration
	reconcileInterval time.Duration
}

func main() {
	cfg, err := workerSettings()
	if err != nil {
		log.Fatalf("APGIC finance worker configuration failed: %v", err)
	}
	storage, err := runtimepostgres.Open(context.Background(), os.Getenv("APGIC_DATABASE_URL"))
	if err != nil {
		log.Fatalf("APGIC finance PostgreSQL readiness failed: %v", err)
	}
	defer storage.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	log.Printf("APGIC finance worker started batch=%d poll=%s reconcile=%s", cfg.batchSize, cfg.pollInterval, cfg.reconcileInterval)

	var loops workercycle.Group
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		outcomes, err := storage.SettleCompletedConsultations(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-settlement", len(outcomes), err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC finance settlement cycle incomplete: processed=%d error=%v", len(outcomes), err)
		}
		for _, outcome := range outcomes {
			log.Printf("APGIC finance settlement order=%s status=%s reason=%s", outcome.OrderID, outcome.Status, outcome.ReasonCode)
		}
	})
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		// Execute only approved bank refunds through the existing
		// canonical durable refund claim. Settlement is confirmed separately
		// by the signed webhook and independent provider readback.
		refundCount, refundErr := storage.AcademyExecutePendingBankRefunds(ctx, cfg.batchSize)
		academyRefunds, consultationRefunds := runtimepostgres.BankRefundExecutionPolicy()
		recordObservation(ctx, storage, "finance-refunds", refundCount, refundErr, !academyRefunds && !consultationRefunds && !runtimepostgres.LiveEventBankRefundExecutionEnabled())
		if refundErr != nil && ctx.Err() == nil {
			log.Printf("APGIC bank refund cycle incomplete: submitted=%d error=%v", refundCount, refundErr)
		} else if refundCount > 0 {
			log.Printf("APGIC bank refunds submitted=%d", refundCount)
		}
	})
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		recovered, recoveryErr := storage.RecoverBankRefundNotifications(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-refund-recovery", recovered, recoveryErr, false)
		if recoveryErr != nil && ctx.Err() == nil {
			log.Printf("APGIC refund proof recovery incomplete: processed=%d", recovered)
		}
	})
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		recovered, recoveryErr := storage.RecoverBankCaptureNotifications(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-capture-recovery", recovered, recoveryErr, false)
		if recoveryErr != nil && ctx.Err() == nil {
			log.Printf("APGIC capture proof recovery incomplete: processed=%d", recovered)
		}
	})
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		recovered, recoveryErr := storage.RecoverAcademyEntitlements(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-entitlement-recovery", recovered, recoveryErr, false)
		if recoveryErr != nil && ctx.Err() == nil {
			log.Printf("APGIC Academy entitlement recovery incomplete: processed=%d", recovered)
		}
	})
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		recovered, recoveryErr := storage.RecoverBankReferences(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-bank-reference-recovery", recovered, recoveryErr, false)
		if recoveryErr != nil && ctx.Err() == nil {
			log.Printf("APGIC bank reference recovery incomplete: processed=%d", recovered)
		}
	})
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		count, err := storage.ObserveUnconfirmedBankRefunds(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-refund-readback", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC refund readback incomplete: confirmed=%d", count)
		}
	})
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		count, err := storage.ObserveUnconfirmedBankCaptures(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-capture-readback", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC capture readback incomplete: confirmed=%d", count)
		}
	})
	loops.Start(ctx, time.Minute, func(ctx context.Context) {
		count, err := storage.RecoverFinancePayouts(ctx, cfg.batchSize)
		recordObservation(ctx, storage, "finance-payout-recovery", count, err, false)
		if err != nil && ctx.Err() == nil {
			log.Printf("APGIC payout recovery incomplete: processed=%d", count)
		}
	})
	var nextReconcileAt time.Time
	loops.Start(ctx, cfg.pollInterval, func(ctx context.Context) {
		// Failed provider reconciliation is not a completed accounting run.
		// Retry it on a bounded cadence rather than leaving unverified money
		// movements unexamined for an entire reconciliation interval.
		if now := time.Now().UTC(); !now.Before(nextReconcileAt) {
			reconciled := reconcileAll(ctx, storage, now, cfg.reconcileInterval)
			status := "OK"
			if !reconciled {
				status = "ERROR"
			}
			if err := storage.RecordWorkerObservation(ctx, "finance-reconciliation", status, 0); err != nil && ctx.Err() == nil {
				log.Print("APGIC reconciliation observation unavailable")
			}
			nextReconcileAt = nextFinanceReconcileAttempt(now, cfg.reconcileInterval, reconciled)
		}
	})
	loops.Wait()
	log.Printf("APGIC finance worker stopped")
}

func reconcileAll(ctx context.Context, storage *runtimepostgres.Checker, now time.Time, bucket time.Duration) bool {
	start, end := reconciliationWindow(now, bucket)
	providers, err := storage.FinanceProviderInstances(ctx)
	if err != nil {
		log.Printf("APGIC finance reconciliation scope unavailable: %v", err)
		return false
	}
	allReconciled := true
	for _, provider := range providers {
		report, err := storage.ReconcileFinanceProvider(ctx, provider, start, end)
		if err != nil {
			allReconciled = false
			log.Printf("APGIC finance reconciliation provider=%s failed: %v", provider, err)
			continue
		}
		if report.Pending > 0 {
			allReconciled = false
		}
		log.Printf("APGIC finance reconciliation provider=%s run=%s matched=%d mismatched=%d pending=%d",
			provider, report.RunID, report.Matched, report.Mismatched, report.Pending)
	}
	return allReconciled
}

// Retry failures on the same durable period bucket. A successful pass returns
// to the configured interval. The retry delay never exceeds the configured
// interval and is never less than one polling tick (500ms minimum in settings).
func nextFinanceReconcileAttempt(now time.Time, interval time.Duration, successful bool) time.Time {
	if successful {
		return now.Add(interval)
	}
	retry := time.Minute
	if interval < retry {
		retry = interval
	}
	return now.Add(retry)
}

// reconciliationWindow aligns runs to bucket boundaries so a restarted worker
// replays the same run id instead of creating overlapping history.
func reconciliationWindow(now time.Time, bucket time.Duration) (time.Time, time.Time) {
	end := now.Truncate(bucket)
	return end.Add(-reconciliationLookback), end
}

func workerSettings() (settings, error) {
	cfg := settings{batchSize: defaultBatchSize, pollInterval: defaultPollInterval, reconcileInterval: defaultReconcileInterval}
	if raw := strings.TrimSpace(os.Getenv("APGIC_FINANCE_BATCH_SIZE")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 || value > 1000 {
			return cfg, fmt.Errorf("APGIC_FINANCE_BATCH_SIZE must be within 1..1000")
		}
		cfg.batchSize = value
	}
	if raw := strings.TrimSpace(os.Getenv("APGIC_FINANCE_POLL_INTERVAL_MS")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 500 || value > 300000 {
			return cfg, fmt.Errorf("APGIC_FINANCE_POLL_INTERVAL_MS must be within 500..300000")
		}
		cfg.pollInterval = time.Duration(value) * time.Millisecond
	}
	if raw := strings.TrimSpace(os.Getenv("APGIC_FINANCE_RECONCILE_INTERVAL_MINUTES")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 5 || value > 1440 {
			return cfg, fmt.Errorf("APGIC_FINANCE_RECONCILE_INTERVAL_MINUTES must be within 5..1440")
		}
		cfg.reconcileInterval = time.Duration(value) * time.Minute
	}
	return cfg, nil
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
