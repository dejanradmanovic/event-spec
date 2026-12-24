package codegen_test

import (
	"context"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/codegen"
	golden "github.com/dejanradmanovic/event-spec/codegen/testdata/golden/go"
	"github.com/dejanradmanovic/event-spec/testutil"
)

// The generated Go code registers each destination's provider under its name, and each
// call goes to the destinations both its event and the source list.
func TestGeneratedGo_DestinationsRegisterProvidersByName(t *testing.T) {
	if _, err := (golden.Destinations{Amplitude: testutil.NewCaptureProvider("x")}).ClientOptions(); err == nil ||
		!strings.Contains(err.Error(), golden.DestinationRelay) {
		t.Fatalf("want an error naming the missing relay destination, got %v", err)
	}

	amp, relay, other := testutil.NewCaptureProvider("x"), testutil.NewCaptureProvider("y"), testutil.NewCaptureProvider("other")
	opts, err := golden.Destinations{Amplitude: amp, Relay: relay}.ClientOptions()
	if err != nil {
		t.Fatal(err)
	}
	client := analytics.NewClient(append(opts, analytics.WithProviders(other))...)
	es := golden.New(client)
	ctx := context.Background()

	// product_viewed lists amplitude and warehouse; the source lists only amplitude of them.
	if err := es.ProductViewed(ctx, golden.ProductViewedProperties{
		Category: golden.ProductViewedCategoryClothing, ProductId: "p1",
	}); err != nil {
		t.Fatal(err)
	}
	// session_started lists none, so it goes to every destination of the source.
	if err := es.SessionStarted(ctx); err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 2 || len(relay.Tracks) != 1 || len(other.Tracks) != 0 {
		t.Errorf("tracks: amplitude %d, relay %d, other %d; want 2, 1, 0", len(amp.Tracks), len(relay.Tracks), len(other.Tracks))
	}
}

func TestGenerate_EventDestinationsNarrowToTheSource(t *testing.T) {
	err := codegen.Run(testEvents(), "go", t.TempDir(), "", "", "", []string{"segment"})
	if err == nil || !strings.Contains(err.Error(), "event product_viewed: none of its destinations (amplitude, warehouse) is a destination of the source (segment)") {
		t.Errorf("want an error naming the event, got %v", err)
	}
}

func TestGenerate_DestinationNamesMustMakeIdentifiers(t *testing.T) {
	for _, tt := range []struct {
		dests []string
		want  string
	}{
		{[]string{"1password"}, "must start with a letter"},
		{[]string{"amplitude-eu", "amplitude_eu"}, "make the same identifier"},
	} {
		err := codegen.Run(testEvents(), "go", t.TempDir(), "", "", "", tt.dests)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: want an error containing %q, got %v", tt.dests, tt.want, err)
		}
	}
}
