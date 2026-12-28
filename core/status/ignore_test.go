package status

import (
	"testing"

	"github.com/l3ony2k/twinnel/core/tailscale"
)

// A notice about a chosen setup can be ignored: it no longer rates the
// state, and stays listed to be brought back.
func TestIgnoredReason(t *testing.T) {
	s := Snapshot{Loaded: true, Tailscale: Tailscale{Reachable: true, State: tailscale.State{BackendState: "Running", Health: []string{"one", "two"}}}}
	Evaluate(&s)
	if len(s.Reasons) != 2 || s.Reasons[0].Key == "" || s.Reasons[0].Key == s.Reasons[1].Key || s.Level != LevelWarn {
		t.Fatalf("reasons %+v level %v", s.Reasons, s.Level)
	}
	s.Ignored = []string{s.Reasons[0].Key}
	Evaluate(&s)
	if len(s.Reasons) != 1 || len(s.IgnoredReasons) != 1 || s.Level != LevelWarn {
		t.Fatalf("one ignored: %+v / %+v", s.Reasons, s.IgnoredReasons)
	}
	s.Ignored = append(s.Ignored, s.Reasons[0].Key)
	Evaluate(&s)
	Evaluate(&s) // re-rating does not pile them up
	if len(s.Reasons) != 0 || len(s.IgnoredReasons) != 2 || s.Level != LevelOK {
		t.Fatalf("both ignored: %+v / %+v, %v", s.Reasons, s.IgnoredReasons, s.Level)
	}
}
