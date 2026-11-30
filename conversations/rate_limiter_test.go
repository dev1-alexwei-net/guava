package conversations

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestConversationRateLimiterStartsFullWithConfiguredBurst(t *testing.T) {
	waiter := newConversationTokenWaiter()
	if got := waiter.limiter.Limit(); got != rate.Every(time.Minute) {
		t.Fatalf("limiter rate = %v, want one token per minute", got)
	}
	if got := waiter.limiter.Burst(); got != conversationTokenCapacity {
		t.Fatalf("limiter burst = %d, want %d", got, conversationTokenCapacity)
	}

	for n := 0; n < conversationTokenCapacity; n++ {
		if err := waiter.Wait(context.Background()); err != nil {
			t.Fatalf("Wait() for initial token %d: %v", n+1, err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := waiter.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait() after consuming burst = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed < 15*time.Millisecond {
		t.Errorf("Wait() returned after %s, want it to wait for the context deadline", elapsed)
	}
}

func TestRateWaiterRefillsAtConfiguredRate(t *testing.T) {
	waiter := newRateWaiter(rate.Every(20*time.Millisecond), 1)
	if err := waiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := time.Now()
	if err := waiter.Wait(ctx); err != nil {
		t.Fatalf("Wait() after refill: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 10*time.Millisecond {
		t.Errorf("refilled token acquired too early after %s", elapsed)
	}
}

func TestRateWaiterConcurrentAcquisitionDoesNotOverdraw(t *testing.T) {
	const burst = 3
	waiter := newRateWaiter(rate.Every(time.Hour), burst)
	var acquired atomic.Int32
	var wait sync.WaitGroup
	for n := 0; n < 100; n++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			if err := waiter.Wait(ctx); err == nil {
				acquired.Add(1)
			}
		}()
	}
	wait.Wait()
	if got := acquired.Load(); got != burst {
		t.Fatalf("successful concurrent acquisitions = %d, want %d", got, burst)
	}
}

func TestRateWaiterHonorsCancellation(t *testing.T) {
	waiter := newRateWaiter(rate.Every(time.Hour), 1)
	if err := waiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	if err := waiter.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait() error = %v, want context.Canceled", err)
	}
}

type countingTokenWaiter struct {
	calls atomic.Int32
}

func (w *countingTokenWaiter) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.calls.Add(1)
	return nil
}
