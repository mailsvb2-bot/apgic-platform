package httpapi

import (
	"context"
	"errors"
	"testing"
)

func TestWaitlistSMTPRetryBoundary(t *testing.T) {
	failure := errors.New("transport failure")
	for _, tc := range []struct {
		name      string
		first     error
		cancelled bool
		wantCalls int
		wantErr   bool
	}{
		{"accepted", nil, false, 1, false},
		{"before data", &smtpBeforeDataError{err: failure}, false, 2, false},
		{"uncertain data", failure, false, 1, true},
		{"cancelled", &smtpBeforeDataError{err: failure}, true, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelled {
				cancel()
			}
			calls := 0
			err := retryBeforeSMTPData(ctx, func() error {
				calls++
				if calls == 1 {
					return tc.first
				}
				return nil
			})
			if calls != tc.wantCalls || (err != nil) != tc.wantErr {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}
