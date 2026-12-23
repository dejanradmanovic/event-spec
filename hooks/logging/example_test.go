package logging_test

import (
	"context"
	"log/slog"
	"os"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks/logging"
	"github.com/dejanradmanovic/event-spec/provider/noop"
)

func ExampleNew() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	client := analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(logging.New(logger)),
	)
	_ = client.Track(context.Background(), analytics.Event{
		Name:       "Product Viewed",
		Properties: map[string]any{"product_id": "SKU-123"},
	})
}

func ExampleWithTraceID() {
	type requestIDKey struct{}

	hook := logging.New(nil,
		logging.WithLevel(slog.LevelDebug),
		logging.WithTraceID(func(ctx context.Context) string {
			id, _ := ctx.Value(requestIDKey{}).(string)
			return id // "" generates one
		}),
	)
	_ = analytics.NewClient(analytics.WithHooks(hook))
}
