package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HTTPCalendarProvider sends a versioned replacement to a configured calendar
// adapter. The adapter must implement idempotency and return the actual event ID.
type HTTPCalendarProvider struct {
	kind     string
	endpoint string
	token    string
	client   *http.Client
}

func NewHTTPCalendarProvider(kind, endpoint, token string) (*HTTPCalendarProvider, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(kind) == "" || len(token) < 32 {
		return nil, ErrInvalidConnector
	}
	return &HTTPCalendarProvider{
		kind: kind, endpoint: endpoint, token: token,
		client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func (p *HTTPCalendarProvider) Kind() string { return p.kind }

func (p *HTTPCalendarProvider) Capabilities() []CapabilityClass {
	return []CapabilityClass{CapabilityCalendar}
}

func (p *HTTPCalendarProvider) Execute(ctx context.Context, capability CapabilityClass, request Request) (Result, error) {
	if p == nil || capability != CapabilityCalendar || request.Validate() != nil {
		return Result{}, ErrInvalidRequest
	}
	var update struct {
		Operation        string    `json:"operation"`
		TargetRef        string    `json:"target_ref"`
		ProviderEventRef string    `json:"provider_event_ref"`
		StartsAt         time.Time `json:"starts_at"`
		EndsAt           time.Time `json:"ends_at"`
	}
	decoder := json.NewDecoder(bytes.NewReader(request.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&update) != nil || (update.Operation != "update_existing" && update.Operation != "delete_existing") ||
		strings.TrimSpace(update.TargetRef) == "" || strings.TrimSpace(update.ProviderEventRef) == "" ||
		update.StartsAt.IsZero() || !update.EndsAt.After(update.StartsAt) {
		return Result{}, ErrInvalidRequest
	}
	body, err := json.Marshal(update)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Idempotency-Key", request.IdempotencyKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return Result{Outcome: OutcomeRetryableFailure}, nil
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return Result{Outcome: OutcomeRetryableFailure}, nil
	case resp.StatusCode != http.StatusOK:
		return Result{Outcome: OutcomeTerminalFailure}, nil
	}
	var receipt struct {
		EventRef       string    `json:"provider_event_ref"`
		Deleted        bool      `json:"deleted"`
		IdempotencyKey string    `json:"idempotency_key"`
		StartsAt       time.Time `json:"starts_at"`
		EndsAt         time.Time `json:"ends_at"`
	}
	decoder = json.NewDecoder(io.LimitReader(resp.Body, 8192))
	decoder.DisallowUnknownFields()
	var trailing any
	if decoder.Decode(&receipt) != nil || !errors.Is(decoder.Decode(&trailing), io.EOF) ||
		receipt.EventRef != update.ProviderEventRef || receipt.IdempotencyKey != request.IdempotencyKey ||
		(update.Operation == "delete_existing" && !receipt.Deleted) ||
		(update.Operation == "update_existing" && (receipt.Deleted || !receipt.StartsAt.Equal(update.StartsAt) || !receipt.EndsAt.Equal(update.EndsAt))) {
		return Result{Outcome: OutcomeAmbiguous}, nil
	}
	return Result{Outcome: OutcomeSuccess, ProviderReference: receipt.EventRef}, nil
}
