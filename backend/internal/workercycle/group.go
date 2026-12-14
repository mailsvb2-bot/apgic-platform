package workercycle

import (
	"context"
	"sync"
	"time"
)

// Group starts one sequential loop per existing owner. Slow work in one
// owner does not delay another; cancellation joins all loops before storage
// is closed. A loop never overlaps its own previous invocation.
type Group struct {
	wg sync.WaitGroup
}

func (g *Group) Start(ctx context.Context, interval time.Duration, run func(context.Context)) {
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			run(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (g *Group) Wait() {
	g.wg.Wait()
}
