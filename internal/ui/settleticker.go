package ui

import "time"

// startDeferredSettleSleeper ends deferred turns whose parent reaction has
// gone quiet. It runs in the background so a conversation that is not on
// screen still gets its Took row at the right boundary; the view only draws
// the result.
func (a *App) startDeferredSettleSleeper() {
	if a.lifeCtx == nil {
		return
	}
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		ticker := time.NewTicker(deferredSettleCheck)
		defer ticker.Stop()
		for {
			select {
			case <-a.lifeCtx.Done():
				return
			case now := <-ticker.C:
				if !a.deferredActive.Load() {
					continue
				}
				a.Post(func() {
					if !a.closed.Load() {
						a.settleDeferredTurns(now)
					}
				})
			}
		}
	}()
}
