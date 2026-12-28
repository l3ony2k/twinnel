package health

import "slices"

// Ignored problems: a warning the user has read and does not want to hear
// about again. It is kept by check, severity and reason, so the same check
// speaks up again when something else goes wrong or a warning turns into a
// failure. Checks still run; only the counts and the lists leave it out.

// severe are the reasons whose failure cannot be ignored: the network or
// name resolution is broken, the controller is open to the network, or an
// installed program was changed.
var severe = map[string]bool{
	ReasonRouteNoIface:    true,
	ReasonRouteLookup:     true,
	ReasonRouteIntoMihomo: true,
	ReasonDNSMihomoDown:   true,
	ReasonDataplaneDial:   true,
	ReasonDataplaneGvisor: true,
	ReasonDataplaneTCP:    true,
	ReasonCtlExposed:      true,
	ReasonBinMihomo:       true,
	ReasonBinTailscale:    true,
}

// CanIgnore reports whether the user may ignore the problem cr: every
// warning, and a failure none of whose reasons is severe.
func CanIgnore(cr CheckReport) bool {
	switch cr.Status {
	case StatusWarn:
		return true
	case StatusFail:
		return len(cr.Reasons) > 0 && !slices.ContainsFunc(cr.Reasons, func(r string) bool { return severe[r] })
	}
	return false
}

// IgnoreKeys are what is remembered when cr is ignored, one per reason.
func IgnoreKeys(cr CheckReport) []string {
	st := cr.Status
	if cr.Was != "" {
		st = cr.Was
	}
	return ignoreKeys(st, cr)
}

func ignoreKeys(st Status, cr CheckReport) []string {
	if len(cr.Reasons) == 0 {
		return []string{string(st) + ":" + cr.ID}
	}
	out := make([]string, len(cr.Reasons))
	for i, r := range cr.Reasons {
		out[i] = string(st) + ":" + cr.ID + ":" + r
	}
	return out
}

// Ignore returns r with the problems whose every reason is in keys marked
// StatusAccepted and Ignored (Was keeps the raw status). An ignored failure
// that is now a warning stays ignored. r itself is not changed; without a
// match it is returned as is.
func Ignore(r *Report, keys []string) *Report {
	if r == nil || len(keys) == 0 {
		return r
	}
	all := func(ks []string) bool {
		return !slices.ContainsFunc(ks, func(k string) bool { return !slices.Contains(keys, k) })
	}
	out := *r
	out.Checks = slices.Clone(r.Checks)
	out.Overall = StatusOK
	changed := false
	for i := range out.Checks {
		cr := &out.Checks[i]
		if CanIgnore(*cr) && (all(ignoreKeys(cr.Status, *cr)) || cr.Status == StatusWarn && all(ignoreKeys(StatusFail, *cr))) {
			cr.Was, cr.Status, cr.Ignored, changed = cr.Status, StatusAccepted, true, true
		}
		out.Overall = Worse(out.Overall, cr.Status)
	}
	if !changed {
		return r
	}
	return &out
}
