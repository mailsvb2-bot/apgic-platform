package workercycle

import (
	"context"
	"testing"
	"time"
)

func TestBlockedOwnerDoesNotPreventIndependentOwner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var group Group
	blocked := make(chan struct{})
	progress := make(chan struct{}, 1)
	group.Start(ctx, time.Millisecond, func(ctx context.Context) {
		close(blocked)
		<-ctx.Done()
	})
	<-blocked
	group.Start(ctx, time.Millisecond, func(context.Context) {
		select {
		case progress <- struct{}{}:
		default:
		}
	})
	select {
	case <-progress:
	case <-time.After(time.Second):
		t.Fatal("independent owner was blocked")
	}
	cancel()
	group.Wait()
}
