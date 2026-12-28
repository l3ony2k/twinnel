package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// A network's search domain is covered once, and kept when the network
// changes or cannot be read.
func TestSearchDomainsReapply(t *testing.T) {
	h := newHarness(t)
	var now []string
	var rerr error
	h.e.SearchDomains = func(context.Context) ([]string, error) { return now, rerr }
	ctx := context.Background()
	h.apply("initial")

	now = []string{"Corp.Example."}
	r, err := h.e.RefreshTailnet(ctx)
	if err != nil || !r.Changed || r.Apply == nil || !r.Apply.Reloaded {
		t.Fatalf("new search domain: %+v %v", r, err)
	}
	if !bytes.Contains(h.disk(), []byte(".corp.example")) {
		t.Fatalf("not covered:\n%s", h.disk())
	}
	for _, c := range []struct {
		now []string
		err error
	}{{now, nil}, {nil, nil}, {nil, errors.New("no resolv.conf")}} {
		now, rerr = c.now, c.err
		if r, err := h.e.RefreshTailnet(ctx); err != nil || r.Changed {
			t.Errorf("%q %v: %+v %v", c.now, c.err, r, err)
		}
	}
}

func TestSearchDomainsLimit(t *testing.T) {
	var seen []string
	for i := range maxSearchDomains {
		seen = append(seen, fmt.Sprintf("n%d.example", i))
	}
	e := &Engine{SearchDomains: func(context.Context) ([]string, error) { return []string{"new.example", "n0.example"}, nil }}
	got := e.searchDomains(context.Background(), seen)
	if len(got) != maxSearchDomains || !slices.Contains(got, "new.example") || !slices.Contains(got, "n0.example") || slices.Contains(got, "n1.example") {
		t.Fatalf("%q", got)
	}
}
