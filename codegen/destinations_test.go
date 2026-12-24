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

// The generated Go code registers each destination's provider under its name, so the
// events' destinations reach it whatever the provider's type name.
func TestGeneratedGo_DestinationsRegisterProvidersByName(t *testing.T) {
	if _, err := (golden.Destinations{Amplitude: testutil.NewCaptureProvider("x")}).ClientOptions(); err == nil ||
		!strings.Contains(err.Error(), golden.DestinationWarehouse) {
		t.Fatalf("want an error naming the missing warehouse destination, got %v", err)
	}

	amp, wh, other := testutil.NewCaptureProvider("x"), testutil.NewCaptureProvider("y"), testutil.NewCaptureProvider("other")
	opts, err := golden.Destinations{Amplitude: amp, Warehouse: wh}.ClientOptions()
	if err != nil {
		t.Fatal(err)
	}
	client := analytics.NewClient(append(opts, analytics.WithProviders(other))...)
	if err := golden.New(client).ProductViewed(context.Background(), golden.ProductViewedProperties{
		Category: golden.ProductViewedCategoryClothing, ProductId: "p1",
	}); err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 1 || len(wh.Tracks) != 1 || len(other.Tracks) != 0 {
		t.Errorf("tracks: amplitude %d, warehouse %d, other %d; want 1, 1, 0", len(amp.Tracks), len(wh.Tracks), len(other.Tracks))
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
