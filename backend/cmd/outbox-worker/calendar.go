package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/security"
)

type calendarRuntime struct {
	instance  connector.Instance
	provider  connector.Provider
	principal security.AuthenticatedServicePrincipal
}

func configuredCalendarRuntime(now time.Time) (*calendarRuntime, error) {
	if os.Getenv("APGIC_CALENDAR_RESCHEDULE_ENABLED") != "1" {
		return nil, nil
	}
	instance, err := connector.NewInstance(os.Getenv("APGIC_CALENDAR_INSTANCE_ID"), connector.CapabilityCalendar,
		os.Getenv("APGIC_CALENDAR_PROVIDER_KIND"), os.Getenv("APGIC_CALENDAR_CONFIG_REF"))
	if err != nil {
		return nil, err
	}
	provider, err := connector.NewHTTPCalendarProvider(instance.ProviderKind,
		os.Getenv("APGIC_CALENDAR_ENDPOINT"), os.Getenv("APGIC_CALENDAR_PROVIDER_TOKEN"))
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(os.Getenv("APGIC_CALENDAR_PRINCIPAL_ID"))
	version := strings.TrimSpace(os.Getenv("APGIC_CALENDAR_CREDENTIAL_VERSION"))
	secret := os.Getenv("APGIC_CALENDAR_SERVICE_CREDENTIAL")
	expiry, err := time.Parse(time.RFC3339, os.Getenv("APGIC_CALENDAR_CREDENTIAL_EXPIRES_AT"))
	if err != nil || !expiry.After(now) {
		return nil, errors.New("calendar service credential expiry is invalid")
	}
	principal, err := security.NewServicePrincipal(id, []string{instance.ExecuteScope})
	if err != nil {
		return nil, err
	}
	credential, err := security.NewServiceCredential(id, version, secret, now, expiry)
	if err != nil {
		return nil, err
	}
	authenticated, err := credential.Authenticate(principal, secret, now)
	if err != nil {
		return nil, err
	}
	return &calendarRuntime{instance: instance, provider: provider, principal: authenticated}, nil
}

func (r *calendarRuntime) deliver(ctx context.Context, storage *runtimepostgres.Checker, batch int) (int, error) {
	if r == nil {
		return 0, nil
	}
	if batch > 5 {
		batch = 5
	}
	return storage.DeliverCalendarReschedules(ctx, r.instance, r.provider, r.principal, batch)
}
