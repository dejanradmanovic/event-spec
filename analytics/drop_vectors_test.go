package analytics_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/testutil"
)

// dropVector is one case of hooks/testdata/drop_vectors.json, which every SDK runs.
type dropVector struct {
	Name      string   `json:"name"`
	Operation string   `json:"operation"`
	Hooks     []string `json:"hooks"` // "pass", "drop:<reason>" or "fail:<message>"
	Expect    struct {
		Error         bool   `json:"error"`
		Dropped       bool   `json:"dropped"`
		Reason        string `json:"reason"`
		BeforeCalls   int    `json:"before_calls"`
		ProviderCalls int    `json:"provider_calls"`
	} `json:"expect"`
}

// vectorHook acts out one of a vector's hooks, and counts the Before calls of the call.
type vectorHook struct {
	hooks.UnimplementedHook
	action string
	calls  *int
}

func (h vectorHook) Before(context.Context, hooks.HookContext, hooks.HookHints) (*hooks.EventEnvelope, error) {
	*h.calls++
	if reason, ok := strings.CutPrefix(h.action, "drop:"); ok {
		return nil, hooks.Drop(reason)
	}
	if msg, ok := strings.CutPrefix(h.action, "fail:"); ok {
		return nil, errors.New(msg)
	}
	return nil, nil
}

// completeRecorder keeps the error its Complete received.
type completeRecorder struct {
	hooks.UnimplementedHook
	err error
}

func (r *completeRecorder) Complete(_ context.Context, _ hooks.HookContext, err error) { r.err = err }

func TestDropVectors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "hooks", "testdata", "drop_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors []dropVector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			var calls int
			completed := &completeRecorder{}
			hs := []hooks.Hook{completed}
			for _, a := range v.Hooks {
				hs = append(hs, vectorHook{action: a, calls: &calls})
			}
			capture := testutil.NewCaptureProvider("capture")
			c := analytics.NewClient(analytics.WithProviders(capture), analytics.WithHooks(hs...))

			ctx := context.Background()
			var callErr error
			switch v.Operation {
			case "track":
				var res analytics.DispatchResult
				res, callErr = c.TrackDetailed(ctx, analytics.Event{Name: "Order Completed"})
				if res.Dropped != v.Expect.Dropped || res.DropReason != v.Expect.Reason {
					t.Errorf("result dropped %v reason %q, want %v %q", res.Dropped, res.DropReason, v.Expect.Dropped, v.Expect.Reason)
				}
			case "identify":
				callErr = c.Identify(ctx, "user-1", nil)
			default:
				t.Fatalf("unknown operation %q", v.Operation)
			}

			if (callErr != nil) != v.Expect.Error {
				t.Errorf("error %v, want error: %v", callErr, v.Expect.Error)
			}
			reason, dropped := hooks.DropReason(completed.err)
			if dropped != v.Expect.Dropped || reason != v.Expect.Reason {
				t.Errorf("Complete saw dropped %v reason %q, want %v %q", dropped, reason, v.Expect.Dropped, v.Expect.Reason)
			}
			if calls != v.Expect.BeforeCalls {
				t.Errorf("%d Before calls, want %d", calls, v.Expect.BeforeCalls)
			}
			if n := len(capture.Tracks) + len(capture.Identifies); n != v.Expect.ProviderCalls {
				t.Errorf("%d provider calls, want %d", n, v.Expect.ProviderCalls)
			}
		})
	}
}

func TestDropReason(t *testing.T) {
	err := hooks.Drop("x")
	if !errors.Is(err, hooks.ErrDropped) {
		t.Fatal("Drop does not match ErrDropped")
	}
	if reason, ok := hooks.DropReason(errors.Join(errors.New("wrapped"), err)); !ok || reason != "x" {
		t.Errorf("DropReason of a wrapped drop = %q, %v", reason, ok)
	}
	if _, ok := hooks.DropReason(errors.New("other")); ok {
		t.Error("another error is not a drop")
	}
}
