package health

import "testing"

func TestIgnore(t *testing.T) {
	one := func(st Status, reasons ...string) *Report {
		return &Report{Overall: st, Checks: []CheckReport{{ID: "x", Result: Result{Status: st, Reasons: reasons}}}}
	}
	warn := one(StatusWarn, "x/a")
	keys := IgnoreKeys(warn.Checks[0])
	got := Ignore(warn, keys)
	if c := got.Checks[0]; c.Status != StatusAccepted || !c.Ignored || c.Was != StatusWarn || got.Overall != StatusOK {
		t.Fatalf("ignored: %+v overall %s", c, got.Overall)
	}
	if warn.Checks[0].Status != StatusWarn {
		t.Error("Ignore changed the raw report")
	}
	if k := IgnoreKeys(got.Checks[0]); len(k) != 1 || k[0] != keys[0] {
		t.Errorf("an ignored check's keys %v, want %v", k, keys)
	}
	// Something new speaks up: another reason, or the same one failing.
	for _, r := range []*Report{one(StatusWarn, "x/a", "x/b"), one(StatusFail, "x/a")} {
		if Ignore(r, keys) != r {
			t.Errorf("still ignored: %+v", r.Checks[0])
		}
	}
	if r := one(StatusWarn, "x/a"); Ignore(r, IgnoreKeys(one(StatusFail, "x/a").Checks[0])) == r {
		t.Error("an ignored failure came back as a warning")
	}
}

// Every warning can be ignored; of the failures, not the severe ones.
func TestCanIgnore(t *testing.T) {
	for _, r := range Reasons() {
		cr := CheckReport{ID: "x", Result: Result{Status: StatusWarn, Reasons: []string{r}}}
		if !CanIgnore(cr) {
			t.Errorf("warning %s cannot be ignored", r)
		}
		cr.Status = StatusFail
		if CanIgnore(cr) == severe[r] {
			t.Errorf("failure %s: ignorable %v", r, !severe[r])
		}
	}
}
