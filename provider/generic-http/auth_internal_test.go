package generichttp

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneFetchAtATime(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	c := newTokenCache(func(context.Context) (Token, error) {
		calls.Add(1)
		<-release
		return Token{AccessToken: "t"}, nil
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tok, err := c.get(context.Background()); err != nil || tok != "t" {
				t.Errorf("get = %q, %v", tok, err)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("fetches = %d, want 1", n)
	}

	// Two rejections of the same token cause one refresh.
	c.invalidate("t")
	if _, err := c.get(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.invalidate("t-stale")
	if _, err := c.get(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("fetches = %d, want 2", n)
	}
}

func TestWaiterCanGiveUp(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	c := newTokenCache(func(context.Context) (Token, error) { <-block; return Token{AccessToken: "t"}, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := c.get(ctx); err != context.DeadlineExceeded {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
}

func TestRefreshTime(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		life, early time.Duration
	}{
		{time.Hour, time.Minute},            // capped at 60s
		{5 * time.Minute, 30 * time.Second}, // a tenth of the lifetime
	} {
		if got := refreshTime(start, start.Add(tc.life)); !got.Equal(start.Add(tc.life - tc.early)) {
			t.Errorf("lifetime %v: refresh at %v, want %v early", tc.life, got.Sub(start), tc.early)
		}
	}
	if !refreshTime(start, time.Time{}).IsZero() {
		t.Error("a token with no expiry should have no refresh time")
	}
}

func TestCachedTokenRefreshesAtRefreshTime(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	c := newTokenCache(func(context.Context) (Token, error) {
		calls.Add(1)
		return Token{AccessToken: "t", Expiry: now.Add(10 * time.Minute)}, nil
	})
	c.now = func() time.Time { return now }
	_, _ = c.get(context.Background())
	now = now.Add(8 * time.Minute)
	_, _ = c.get(context.Background())
	if calls.Load() != 1 {
		t.Fatalf("refreshed too early")
	}
	now = now.Add(time.Minute + time.Second) // past 10m - 60s
	_, _ = c.get(context.Background())
	if calls.Load() != 2 {
		t.Errorf("fetches = %d, want 2", calls.Load())
	}
}
