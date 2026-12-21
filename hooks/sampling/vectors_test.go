package sampling_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"hash/fnv"
	"os"
	"path/filepath"
	"testing"

	"github.com/dejanradmanovic/event-spec/hooks/sampling"
	"github.com/dejanradmanovic/event-spec/spec"
)

var updateVectors = flag.Bool("update", false, "rewrite testdata/fnv1a32_vectors.json")

// vectorIDs are hashed into testdata/fnv1a32_vectors.json, the user_id_hash reference that
// every SDK runtime tests against. Non-ASCII ids pin hashing over UTF-8 bytes, not UTF-16
// code units or code points. Change the list, then run `go test ./hooks/sampling -update`.
var vectorIDs = []string{
	"",
	"user-abc-123",
	"user-42",
	"ü",
	"😀",
	"José García",
	"a-very-long-user-id-0123456789-abcdefghijklmnopqrstuvwxyz",
}

var vectorRates = []float64{0.01, 0.25, 0.5, 0.75, 0.99}

type vectorDecision struct {
	Rate float64 `json:"rate"`
	Keep bool    `json:"keep"`
}

type vector struct {
	UserID    string           `json:"user_id"`
	FNV1a32   uint32           `json:"fnv1a32"`
	Decisions []vectorDecision `json:"decisions"`
}

// TestSamplingVectors_matchTestdata checks the hook's decisions against the shared vector
// file, so the file can't drift from what the Go runtime actually does.
func TestSamplingVectors_matchTestdata(t *testing.T) {
	var vectors []vector
	for _, id := range vectorIDs {
		h := fnv.New32a()
		_, _ = h.Write([]byte(id))
		v := vector{UserID: id, FNV1a32: h.Sum32()}
		for _, rate := range vectorRates {
			hook := sampling.New(lookupFor(eventWithSampling(spec.SamplingUserIDHash, rate)))
			_, err := hook.Before(context.Background(), trackHC("Event A", id), nil)
			if err != nil && !errors.Is(err, sampling.ErrSampled) {
				t.Fatalf("Before(%q, %v): %v", id, rate, err)
			}
			v.Decisions = append(v.Decisions, vectorDecision{Rate: rate, Keep: err == nil})
		}
		vectors = append(vectors, v)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(vectors); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join("testdata", "fnv1a32_vectors.json")
	if *updateVectors {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run `go test ./hooks/sampling -update` to create it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), buf.Bytes()) {
		t.Fatalf("%s is out of date: run `go test ./hooks/sampling -update`", path)
	}
}
