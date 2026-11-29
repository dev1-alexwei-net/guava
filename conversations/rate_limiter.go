package conversations

import (
	"context"
	"errors"
	"time"

	"golang.org/x/time/rate"
)

const conversationTokenCapacity = 10

// rateWaiter adapts x/time/rate to TokenWaiter while preserving the previous
// waiter's behavior of returning the context error when a deadline expires.
type rateWaiter struct {
	limiter *rate.Limiter
}

func newConversationTokenWaiter() *rateWaiter {
	return newRateWaiter(rate.Every(time.Minute), conversationTokenCapacity)
}

func newRateWaiter(limit rate.Limit, burst int) *rateWaiter {
	return &rateWaiter{limiter: rate.NewLimiter(limit, burst)}
}

func (w *rateWaiter) Wait(ctx context.Context) error {
	if w == nil || w.limiter == nil {
		return errors.New("rate limiter is nil")
	}
	if ctx == nil {
		return errors.New("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w.limiter.Wait(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		// Limiter.Wait rejects a reservation that cannot fit before the
		// deadline. The former waiter stayed blocked until the context ended.
		// Preserve that observable timing and return context.DeadlineExceeded.
		if _, ok := ctx.Deadline(); ok {
			<-ctx.Done()
			return ctx.Err()
		}
		return err
	}
	return nil
}
