package analytics_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/testutil"
)

func TestWithDestinations_sendsOnlyToNamedProviders(t *testing.T) {
	amp := testutil.NewCaptureProvider("amplitude")
	eu := testutil.NewCaptureProvider("amplitude")
	seg := testutil.NewCaptureProvider("segment")
	client := analytics.NewClient(
		analytics.WithProviders(amp, seg),
		analytics.WithNamedProvider("amplitude-eu", eu),
	)
	ctx := context.Background()

	// Matched by type name, and by the name given at registration.
	if err := client.Track(ctx, analytics.Event{Name: "A"}, analytics.WithDestinations("amplitude", "amplitude-eu")); err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 1 || len(eu.Tracks) != 1 || len(seg.Tracks) != 0 {
		t.Fatalf("tracks: amplitude=%d amplitude-eu=%d segment=%d, want 1 1 0", len(amp.Tracks), len(eu.Tracks), len(seg.Tracks))
	}

	// A provider registered under a name isn't matched by its type name.
	if err := client.Track(ctx, analytics.Event{Name: "B"}, analytics.WithDestinations("segment")); err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 1 || len(eu.Tracks) != 1 || len(seg.Tracks) != 1 {
		t.Fatalf("tracks: amplitude=%d amplitude-eu=%d segment=%d, want 1 1 1", len(amp.Tracks), len(eu.Tracks), len(seg.Tracks))
	}

	// No destinations: every provider.
	if err := client.Track(ctx, analytics.Event{Name: "C"}); err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 2 || len(eu.Tracks) != 2 || len(seg.Tracks) != 2 {
		t.Fatalf("tracks: amplitude=%d amplitude-eu=%d segment=%d, want 2 2 2", len(amp.Tracks), len(eu.Tracks), len(seg.Tracks))
	}
}

func TestWithDestinations_noMatchSendsNothing(t *testing.T) {
	amp := testutil.NewCaptureProvider("amplitude")
	client := analytics.NewClient(analytics.WithProviders(amp))
	res, err := client.TrackDetailed(context.Background(), analytics.Event{Name: "A"}, analytics.WithDestinations("warehouse"))
	if err != nil {
		t.Fatal(err)
	}
	if len(amp.Tracks) != 0 || len(res.Success)+len(res.Failed) != 0 {
		t.Fatalf("want nothing sent, got %d tracks, result %+v", len(amp.Tracks), res)
	}
}

func TestWithDestinations_appliesToIdentify(t *testing.T) {
	amp := testutil.NewCaptureProvider("amplitude")
	seg := testutil.NewCaptureProvider("segment")
	client := analytics.NewClient(analytics.WithProviders(amp, seg))
	if err := client.Identify(context.Background(), "u1", nil, analytics.WithDestinations("segment")); err != nil {
		t.Fatal(err)
	}
	if len(amp.Identifies) != 0 || len(seg.Identifies) != 1 {
		t.Fatalf("identifies: amplitude=%d segment=%d, want 0 1", len(amp.Identifies), len(seg.Identifies))
	}
}

func TestAddNamedProvider_andWithTransactionKeepNames(t *testing.T) {
	eu := testutil.NewCaptureProvider("amplitude")
	client := analytics.NewClient()
	client.AddProvider(testutil.NewCaptureProvider("segment"))
	client.AddNamedProvider("amplitude-eu", eu)
	tx := client.WithTransaction(analytics.TransactionContext{})
	if err := tx.Track(context.Background(), analytics.Event{Name: "A"}, analytics.WithDestinations("amplitude-eu")); err != nil {
		t.Fatal(err)
	}
	if len(eu.Tracks) != 1 {
		t.Fatalf("amplitude-eu got %d tracks, want 1", len(eu.Tracks))
	}
}

func TestWithContextProperties_keepsOnlyListedAttributesAndIdentity(t *testing.T) {
	c := testutil.NewCaptureProvider("amplitude")
	client := analytics.NewClient(analytics.WithProviders(c), analytics.WithContext(analytics.AnalyticsContext{
		UserID:      "u1",
		AnonymousID: "a1",
		Attributes:  map[string]any{"session_id": "s1", "locale": "en", "plan": "pro"},
	}))
	ctx := context.Background()
	if err := client.Track(ctx, analytics.Event{Name: "A"}, analytics.WithContextProperties("session_id", "user_id")); err != nil {
		t.Fatal(err)
	}
	if err := client.Track(ctx, analytics.Event{Name: "B"}); err != nil {
		t.Fatal(err)
	}
	narrowed, all := c.Tracks[0], c.Tracks[1]
	if narrowed.UserID != "u1" || narrowed.AnonymousID != "a1" {
		t.Errorf("identity dropped: user %q anonymous %q", narrowed.UserID, narrowed.AnonymousID)
	}
	if narrowed.MessageContext.Extra["session_id"] != "s1" || narrowed.MessageContext.Locale != "" ||
		narrowed.MessageContext.Extra["plan"] != nil {
		t.Errorf("want only session_id attached, got %+v", narrowed.MessageContext)
	}
	if all.MessageContext.Locale != "en" || all.MessageContext.Extra["plan"] != "pro" {
		t.Errorf("without a list, want every attribute, got %+v", all.MessageContext)
	}
}

func TestUnregisteredDestinationWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	c := testutil.NewCaptureProvider("amplitude")
	client := analytics.NewClient(analytics.WithProviders(c), analytics.WithLogger(logger))
	ctx := context.Background()

	for range 2 {
		if err := client.Track(ctx, analytics.Event{Name: "A"}, analytics.WithDestinations("amplitude", "amp")); err != nil {
			t.Fatal(err)
		}
	}
	// A transaction shares the client's record of what it warned about.
	if err := client.WithTransaction(analytics.TransactionContext{}).Track(ctx, analytics.Event{Name: "B"},
		analytics.WithDestinations("amp")); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if n := strings.Count(out, "level=WARN"); n != 1 {
		t.Fatalf("want one warning, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, `destination=amp`) || !strings.Contains(out, `event=A`) {
		t.Errorf("want the warning to name the event and destination, got:\n%s", out)
	}
	if len(c.Tracks) != 2 {
		t.Errorf("amplitude got %d tracks, want 2", len(c.Tracks))
	}
}

func TestNoWarningWhenEveryDestinationMatches(t *testing.T) {
	var buf bytes.Buffer
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("amplitude")),
		analytics.WithLogger(slog.New(slog.NewTextHandler(&buf, nil))),
	)
	ctx := context.Background()
	_ = client.Track(ctx, analytics.Event{Name: "A"}, analytics.WithDestinations("amplitude"))
	_ = client.Track(ctx, analytics.Event{Name: "A"})
	if buf.Len() != 0 {
		t.Errorf("want no warning, got:\n%s", buf.String())
	}
}
