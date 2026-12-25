package server

import (
	"context"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/spec"
)

// envRef stands in for a "${VAR}" value while a destination is checked. Its value is the
// variable's name.
type envRef string

// placeholderValue is what a "${VAR}" string reads as during a check.
const placeholderValue = "placeholder"

// placeholderString is what a "${VAR}" value of key reads as during a check: an absolute
// URL for a URL or host, nothing for a setting with a fixed set of values, which then
// takes its default, and placeholderValue for anything else.
func placeholderString(key string) string {
	switch {
	case strings.Contains(key, "url") || key == "host":
		return "https://placeholder.invalid"
	case key == "region" || key == "api" || key == "method" || key == "type" ||
		key == "grant_type" || key == "client_auth":
		return ""
	default:
		return placeholderValue
	}
}

// checkDestination reports a destination config the server could not build a provider
// from, such as a missing required key, a value of the wrong type or two settings that
// exclude each other. A "${VAR}" value counts as set, whether or not the variable is set
// here: the destination may be sent from SDKs that read the variable in their own
// environment. A provider type the server doesn't build, such as event-spec or custom, is
// not checked.
func checkDestination(dest spec.DestinationDef) error {
	dest.Config = withEnvRefs(dest.Config)
	p, err := buildProvider(&dest)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = p.Shutdown(ctx)
	return nil
}

// withEnvRefs copies config, with each "${VAR}" string, at any depth, as an envRef.
func withEnvRefs(config map[string]any) map[string]any {
	if config == nil {
		return nil
	}
	out := make(map[string]any, len(config))
	for k, v := range config {
		out[k] = withEnvRef(v)
	}
	return out
}

func withEnvRef(v any) any {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "${") && strings.HasSuffix(x, "}") {
			return envRef(x[2 : len(x)-1])
		}
		return x
	case map[string]any:
		return withEnvRefs(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = withEnvRef(item)
		}
		return out
	default:
		return v
	}
}
