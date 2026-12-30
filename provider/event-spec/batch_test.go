package eventspec_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

// batchServer keeps the message IDs of each batch it gets, and the size of its body. answer
// picks the status from the IDs.
type batchServer struct {
	mu      sync.Mutex
	batches [][]string
	sizes   []int
	url     string
}

func newBatchServer(t *testing.T, answer func(ids []string) int) *batchServer {
	t.Helper()
	s := &batchServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/batch" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Events []struct {
				MessageID string `json:"message_id"`
			} `json:"events"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
		}
		var ids []string
		for _, e := range req.Events {
			ids = append(ids, e.MessageID)
		}
		s.mu.Lock()
		s.batches = append(s.batches, ids)
		s.sizes = append(s.sizes, len(body))
		s.mu.Unlock()
		w.WriteHeader(answer(ids))
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *batchServer) got() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.batches)
}

func accept([]string) int { return http.StatusAccepted }

func batchProvider(t *testing.T, url string, pc provider.ProviderConfig) *eventspec.ServerProvider {
	t.Helper()
	pc.RetryConfig = provider.RetryConfig{MaxRetries: 1, InitialBackoff: time.Millisecond}
	p, err := eventspec.New(eventspec.Config{ProviderConfig: pc, BaseURL: url, APIKey: "k", Source: "s"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func track(t *testing.T, p *eventspec.ServerProvider, id string, props map[string]any) {
	t.Helper()
	if err := p.Track(context.Background(), provider.TrackMessage{MessageID: id, EventName: "E", Properties: props}); err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, got, want [][]string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("batches = %v, want %v", got, want)
	}
}

func TestBatch_KeepsTheOrderOfDifferentCalls(t *testing.T) {
	s := newBatchServer(t, accept)
	p := batchProvider(t, s.url, provider.ProviderConfig{})
	ctx := context.Background()
	track(t, p, "1", nil)
	_ = p.Identify(ctx, provider.IdentifyMessage{MessageID: "2"})
	_ = p.Group(ctx, provider.GroupMessage{MessageID: "3"})
	_ = p.Page(ctx, provider.PageMessage{MessageID: "4"})
	_ = p.Alias(ctx, provider.AliasMessage{MessageID: "5"})
	track(t, p, "6", nil)
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	equal(t, s.got(), [][]string{{"1", "2", "3", "4", "5", "6"}})
}

func TestBatch_IsSentWhenItIsFull(t *testing.T) {
	s := newBatchServer(t, accept)
	p := batchProvider(t, s.url, provider.ProviderConfig{BatchSize: 2, FlushInterval: time.Hour})
	track(t, p, "1", nil)
	track(t, p, "2", nil)
	for deadline := time.Now().Add(5 * time.Second); len(s.got()) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a full batch wasn't sent")
		}
	}
	equal(t, s.got(), [][]string{{"1", "2"}})
	_ = p.Shutdown(context.Background())
}

func TestBatch_IsSentOnTheTimer(t *testing.T) {
	s := newBatchServer(t, accept)
	p := batchProvider(t, s.url, provider.ProviderConfig{FlushInterval: 5 * time.Millisecond})
	track(t, p, "1", nil)
	for deadline := time.Now().Add(5 * time.Second); len(s.got()) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the timer sent nothing")
		}
	}
	_ = p.Shutdown(context.Background())
}

func TestBatch_IsSplitByBytes(t *testing.T) {
	s := newBatchServer(t, accept)
	p := batchProvider(t, s.url, provider.ProviderConfig{})
	big := map[string]any{"text": strings.Repeat("x", 400_000)}
	for _, id := range []string{"1", "2", "3"} {
		track(t, p, id, big)
	}
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	equal(t, s.got(), [][]string{{"1", "2"}, {"3"}})
	if s.sizes[0] > 1<<20 {
		t.Errorf("a request of %d bytes", s.sizes[0])
	}
}

// One event that the server refuses doesn't take the others with it.
func TestBatch_RefusedIsSentInHalves(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge} {
		s := newBatchServer(t, func(ids []string) int {
			if slices.Contains(ids, "3") {
				return status
			}
			return http.StatusAccepted
		})
		p := batchProvider(t, s.url, provider.ProviderConfig{})
		for _, id := range []string{"1", "2", "3", "4"} {
			track(t, p, id, nil)
		}
		err := p.Flush(context.Background())
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
			t.Errorf("Flush = %v, want the status %d", err, status)
		}
		equal(t, s.got(), [][]string{{"1", "2", "3", "4"}, {"1", "2"}, {"3", "4"}, {"3"}, {"4"}})
	}
}

// A wrong key would fail every half as well.
func TestBatch_OtherStatusesAreNotSplit(t *testing.T) {
	s := newBatchServer(t, func([]string) int { return http.StatusUnauthorized })
	p := batchProvider(t, s.url, provider.ProviderConfig{})
	track(t, p, "1", nil)
	track(t, p, "2", nil)
	if err := p.Flush(context.Background()); err == nil {
		t.Error("Flush = nil, want an error")
	}
	equal(t, s.got(), [][]string{{"1", "2"}})
}

func TestBatch_UnencodableEventIsLeftOut(t *testing.T) {
	s := newBatchServer(t, accept)
	p := batchProvider(t, s.url, provider.ProviderConfig{})
	track(t, p, "1", nil)
	track(t, p, "2", map[string]any{"ratio": math.NaN()})
	track(t, p, "3", nil)
	if err := p.Flush(context.Background()); err == nil || !strings.Contains(err.Error(), "NaN") {
		t.Errorf("Flush = %v, want an error naming NaN", err)
	}
	equal(t, s.got(), [][]string{{"1", "3"}})
}
