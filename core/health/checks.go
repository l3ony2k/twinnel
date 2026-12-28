package health

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/l3ony2k/twinnel/core/sysdns"
)

// DefaultRegistry returns a registry with all built-in checks, in report order.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	for _, c := range []Check{
		TailnetRoute{}, TUNExclude{}, TailscaleRules{}, MagicDNS{}, PeerNames{},
		ResolverBinding{}, FakeIPMode{},
		SystemDNS{}, VPNConflict{}, CompetitorAutostart{}, TUNDataplane{}, LeakGuard{}, LeakEgress{}, ControllerOwnerCheck{}, Controller{},
		BinaryIntegrity{},
	} {
		r.Register(c)
	}
	return r
}

// tunConfig returns the TUN settings, preferring the running mihomo.
func tunConfig(ctx context.Context, env Env) (TUNConfig, string, error) {
	L := tx(ctx)
	if rt, err := env.MihomoRuntime(ctx); err == nil {
		return rt.Configs.TUN, L.srcRuntime, nil
	}
	cfg, err := env.MihomoConfig(ctx)
	if err != nil {
		return TUNConfig{}, "", err
	}
	return cfg.TUN, L.srcFile, nil
}

// mihomoRules returns the rules, preferring the running mihomo.
func mihomoRules(ctx context.Context, env Env) ([]MihomoRule, string, error) {
	L := tx(ctx)
	if rt, err := env.MihomoRuntime(ctx); err == nil && len(rt.Rules) > 0 {
		return rt.Rules, L.srcRuntime, nil
	}
	cfg, err := env.MihomoConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	return cfg.Rules, L.srcFile, nil
}

func runningTailscale(ctx context.Context, env Env) (*TailscaleStatus, *Result) {
	L := tx(ctx)
	ts, err := env.Tailscale(ctx)
	if err != nil {
		r := skipErr(L.msgTSUnavailable, err)
		return nil, &r
	}
	if ts.BackendState != "Running" {
		r := skipErr(L.msgTSNotRunning, "BackendState="+ts.BackendState)
		return nil, &r
	}
	return ts, nil
}

// ---------------------------------------------------------------------------

// TailnetRoute: tailnet traffic is routed to Tailscale's tun, not mihomo's.
type TailnetRoute struct{}

func (TailnetRoute) ID() string            { return "tailnet-route" }
func (c TailnetRoute) Title() string       { return c.title(&zhTexts) }
func (TailnetRoute) title(L *texts) string { return L.titleTailnetRoute }
func (TailnetRoute) Platforms() []string   { return AllPlatforms }

func (TailnetRoute) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	ts, r := runningTailscale(ctx, env)
	if r != nil {
		return *r
	}
	ifs, err := env.Interfaces(ctx)
	if r, ok := unsupportedErr(ctx, env, err); ok {
		return r
	}
	if err != nil {
		return Result{Status: StatusFail, Summary: fmt.Sprintf(L.msgReadFailed, "interfaces", err), Reasons: []string{ReasonReadFailed}}
	}
	tsIf := ""
	for _, a := range ts.TailscaleIPs {
		if tsIf = interfaceWith(ifs, a); tsIf != "" {
			break
		}
	}
	if tsIf == "" {
		if !ts.TUN {
			return skipText(L.msgTSUserspace)
		}
		return Result{Status: StatusFail, Summary: L.msgTSNoIface, Reasons: []string{ReasonRouteNoIface}}
	}
	mihomoIf := ""
	if t, _, err := tunConfig(ctx, env); err == nil && t.Enable {
		mihomoIf = t.Device
	}

	dests := []netip.Addr{QuadAddr}
	n := 0
	for _, p := range ts.Peers {
		if p.Online && n < 3 {
			for _, a := range p.TailscaleIPs {
				if a.Is4() {
					dests = append(dests, a)
					n++
					break
				}
			}
		}
	}
	for _, a := range ts.TailscaleIPs {
		if a.Is6() {
			dests = append(dests, QuadAddrV6)
			break
		}
	}

	res := Result{Status: StatusOK, Summary: fmt.Sprintf(L.msgRouteOK, tsIf)}
	res.Evidence = append(res.Evidence, fmt.Sprintf(L.evTSIface, tsIf, mihomoIfLabel(mihomoIf)))
	var bad []string
	for _, d := range dests {
		rl, err := env.RouteGet(ctx, d.String())
		if r, ok := unsupportedErr(ctx, env, err); ok {
			return r
		}
		if err != nil {
			res.Evidence = append(res.Evidence, fmt.Sprintf("%s → %v", d, err))
			res.Status = Worse(res.Status, StatusWarn)
			res.because(ReasonRouteLookup)
			continue
		}
		line := fmt.Sprintf("%s → %s", d, rl.Interface)
		if rl.Gateway != "" {
			line += " via " + rl.Gateway
		}
		switch {
		case rl.Interface == tsIf:
		case mihomoIf != "" && rl.Interface == mihomoIf:
			line += "  ← " + L.evIntoMihomo
			bad = append(bad, d.String())
			res.because(ReasonRouteIntoMihomo)
		default:
			line += "  ← " + L.evNotTS
			bad = append(bad, d.String())
			res.because(ReasonRouteElsewhere)
		}
		res.Evidence = append(res.Evidence, line)
	}
	if routes, err := env.Routes(ctx); err == nil {
		for _, rt := range routes {
			if rt.Interface == tsIf && (rt.Destination == "100.64/10" || rt.Destination == "100.64.0.0/10" || strings.HasPrefix(rt.Destination, "fd7a:115c:a1e0::/48")) {
				res.Evidence = append(res.Evidence, fmt.Sprintf(L.evRouteEntry, rt.Destination, rt.Interface))
			}
		}
	}
	if len(bad) > 0 {
		res.Status = StatusFail
		res.Summary = fmt.Sprintf(L.msgRouteBad, strings.Join(bad, ", "))
		res.Fix = &FixHint{Text: L.fixRouteBad, AutoFix: FixCoexist}
		res.Reasons = removeReason(res.Reasons, ReasonRouteLookup)
	}
	return res
}

func mihomoIfLabel(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// ---------------------------------------------------------------------------

// TUNExclude: mihomo's TUN route-exclude-address covers the tailnet ranges.
type TUNExclude struct{}

func (TUNExclude) ID() string            { return "tun-route-exclude" }
func (c TUNExclude) Title() string       { return c.title(&zhTexts) }
func (TUNExclude) title(L *texts) string { return L.titleTUNExclude }
func (TUNExclude) Platforms() []string   { return AllPlatforms }

func (TUNExclude) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	t, src, err := tunConfig(ctx, env)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	if !t.Enable {
		return skipText(L.msgTUNOff)
	}
	ts, r := runningTailscale(ctx, env)
	if r != nil {
		return *r // no tailnet to keep out of the TUN
	}
	res := Result{Status: StatusOK, Summary: L.msgExcludeOK}
	res.Evidence = append(res.Evidence, fmt.Sprintf(L.evExcludeList, src, strings.Join(t.RouteExcludeAddress, ", ")))
	var missing []string
	for _, want := range []netip.Prefix{TailnetV4, TailnetV6} {
		if by, ok := covers(t.RouteExcludeAddress, want); ok {
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evCoveredBy, want, by))
		} else if why := excludeNotNeeded(ctx, env, ts, want); why != "" {
			// The list is a means: what counts is where the traffic goes.
			res.Summary = L.msgExcludeNotNeeded
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evNotExcluded, want, why))
		} else {
			missing = append(missing, want.String())
		}
	}
	if len(missing) > 0 {
		res.Status = StatusFail
		res.Summary = fmt.Sprintf(L.msgExcludeMissing, strings.Join(missing, ", "))
		res.Fix = &FixHint{Text: L.fixExclude, AutoFix: FixCoexist}
		res.because(ReasonExcludeMissing)
	}
	return res
}

// ---------------------------------------------------------------------------

// excludeNotNeeded says why tailnet range p needs no exclude: this device has
// no address in it, or its traffic goes to Tailscale anyway. "" if it does.
func excludeNotNeeded(ctx context.Context, env Env, ts *TailscaleStatus, p netip.Prefix) string {
	L := tx(ctx)
	probe := QuadAddr
	if p == TailnetV6 {
		probe = QuadAddrV6
	}
	ifs, err := env.Interfaces(ctx)
	if err != nil {
		return ""
	}
	used := false
	for _, a := range ts.TailscaleIPs {
		if !p.Contains(a) {
			continue
		}
		used = true
		tsIf := interfaceWith(ifs, a)
		if rl, err := env.RouteGet(ctx, probe.String()); err == nil && tsIf != "" && rl.Interface == tsIf {
			return fmt.Sprintf("%s → %s", probe, tsIf)
		}
	}
	if !used && len(ts.TailscaleIPs) > 0 {
		return L.evRangeUnused
	}
	return ""
}

// ---------------------------------------------------------------------------

// TailscaleRules: tailscaled, control plane, DERP and tailnet IPs hit DIRECT
// before any proxy rule.
type TailscaleRules struct{}

func (TailscaleRules) ID() string            { return "tailscale-direct-rules" }
func (c TailscaleRules) Title() string       { return c.title(&zhTexts) }
func (TailscaleRules) title(L *texts) string { return L.titleTailscaleRules }
func (TailscaleRules) Platforms() []string   { return AllPlatforms }

func (TailscaleRules) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	if _, r := runningTailscale(ctx, env); r != nil {
		return *r
	}
	rules, src, err := mihomoRules(ctx, env)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	// Rules only apply in rule mode: global sends everything to GLOBAL,
	// direct sends everything DIRECT.
	if rt, err := env.MihomoRuntime(ctx); err == nil {
		switch strings.ToLower(rt.Configs.Mode) {
		case "direct":
			return Result{Status: StatusOK, Summary: L.msgRulesDirect}
		case "global":
			ch := followNow(rt.Proxies, "GLOBAL")
			final := ch[len(ch)-1]
			if final != "DIRECT" {
				// The user's own choice, and Tailscale still works (slower).
				return Result{Status: StatusWarn, Summary: fmt.Sprintf(L.msgRulesGlobal, final),
					Evidence: []string{strings.Join(ch, " → ")}, Fix: &FixHint{Text: L.fixRulesGlobal, AutoFix: FixModeRule},
					Reasons: []string{ReasonRulesGlobal}}
			}
			return Result{Status: StatusOK, Summary: L.msgRulesDirect, Evidence: []string{strings.Join(ch, " → ")}}
		}
	}
	if len(rules) == 0 {
		return skipText(L.msgNoRules)
	}
	tsProcess := "tailscaled"
	if env.Platform() == Windows {
		tsProcess = "tailscaled.exe" // mihomo matches the executable's base name
	}
	probes := []probe{
		{process: tsProcess},
		{domain: "controlplane.tailscale.com"},
		{domain: "login.tailscale.com"},
		{domain: "derp1.tailscale.com"},
		{ip: netip.MustParseAddr("100.100.100.100")},
		{ip: netip.MustParseAddr("fd7a:115c:a1e0::53")},
	}
	res := Result{Status: StatusOK, Summary: L.msgRulesOK}
	res.Evidence = append(res.Evidence, fmt.Sprintf(L.evRuleCount, src, len(rules)))
	var bad, risky []string
	for _, p := range probes {
		first, shadow := evalRules(rules, p)
		switch {
		case first == nil:
			res.Evidence = append(res.Evidence, fmt.Sprintf("%s → %s", p, L.evNoMatch))
			bad = append(bad, p.String())
		case first.Target != "DIRECT":
			res.Evidence = append(res.Evidence, fmt.Sprintf("%s → %s  ← %s", p, ruleString(*first), L.evNotDirect))
			bad = append(bad, p.String())
		case len(shadow) > 0:
			res.Evidence = append(res.Evidence, fmt.Sprintf("%s → %s  ← "+L.evShadowed, p, ruleString(*first), ruleString(shadow[0])))
			risky = append(risky, p.String())
		default:
			res.Evidence = append(res.Evidence, fmt.Sprintf("%s → %s", p, ruleString(*first)))
		}
	}
	switch {
	case len(bad) > 0:
		res.Status = StatusFail
		res.Summary = fmt.Sprintf(L.msgRulesBad, strings.Join(bad, ", "))
		res.Fix = &FixHint{Text: L.fixRules, AutoFix: FixCoexist}
		res.because(ReasonRulesNotDirect)
	case len(risky) > 0:
		res.Status = StatusWarn
		res.Summary = fmt.Sprintf(L.msgRulesRisky, strings.Join(risky, ", "))
		res.Fix = &FixHint{Text: L.fixRules, AutoFix: FixCoexist}
		res.because(ReasonRulesShadowed)
	}
	return res
}

// ---------------------------------------------------------------------------

// MagicDNS: MagicDNS names resolve to tailnet IPs, not fake-ips, through
// both the system resolver and mihomo's DNS.
type MagicDNS struct{}

func (MagicDNS) ID() string            { return "magicdns" }
func (c MagicDNS) Title() string       { return c.title(&zhTexts) }
func (MagicDNS) title(L *texts) string { return L.titleMagicDNS }
func (MagicDNS) Platforms() []string   { return AllPlatforms }

func (MagicDNS) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	ts, r := runningTailscale(ctx, env)
	if r != nil {
		return *r
	}
	if !ts.MagicDNS {
		return skipText(L.msgMagicDNSOff)
	}
	cfg, _ := env.MihomoConfig(ctx)
	fake := fakeIPRange(cfg)

	type name struct {
		n     string
		short bool
	}
	var names []name
	if self := strings.TrimSuffix(ts.Self.DNSName, "."); self != "" {
		names = append(names, name{self, false})
	}
	n := 0
	for _, p := range ts.Peers {
		if !p.Online || p.DNSName == "" || n >= 2 {
			continue
		}
		names = append(names, name{strings.TrimSuffix(p.DNSName, "."), false}, name{p.ShortName(), true})
		n++
	}

	// Look everything up in parallel: a slow mihomo answer costs seconds.
	type lookup struct {
		sys, mh       DNSAnswer
		sysErr, mhErr error
	}
	found := make([]lookup, len(names))
	var wg sync.WaitGroup
	for i, nm := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found[i].sys, found[i].sysErr = env.LookupSystem(ctx, nm.n)
			found[i].mh, found[i].mhErr = env.LookupMihomo(ctx, nm.n)
		}()
	}
	wg.Wait()

	res := Result{Status: StatusOK, Summary: L.msgMagicOK}
	var sysFail, mihomoFake, mihomoNoAnswer []string
	noResolver, sysFake := false, false
	var shortFake []string // short names the system gets a fake-ip for
	for i, nm := range names {
		sys, err := found[i].sys, found[i].sysErr
		switch {
		case err != nil:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evSys, nm.n, err.Error()))
			sysFail = append(sysFail, nm.n)
		case anyIn(sys.Addrs, fake):
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evSys, nm.n, addrs(L, sys)+"  ← fake-ip"))
			sysFail = append(sysFail, nm.n)
			sysFake = true
			if nm.short {
				shortFake = append(shortFake, nm.n)
			}
		case !anyTailnet(sys.Addrs):
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evSys, nm.n, addrs(L, sys)+"  ← "+L.evNotTailnet))
			sysFail = append(sysFail, nm.n)
		default:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evSys, nm.n, addrs(L, sys)))
		}
		mh, err := found[i].mh, found[i].mhErr
		switch {
		case errors.Is(err, ErrDNSTimeout):
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, nm.n, L.evDNSTimeout))
			mihomoNoAnswer = append(mihomoNoAnswer, nm.n)
		case err != nil:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, nm.n, err.Error()))
			mihomoNoAnswer = append(mihomoNoAnswer, nm.n)
		case anyIn(mh.Addrs, fake):
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, nm.n, addrs(L, mh)+"  ← fake-ip"))
			mihomoFake = append(mihomoFake, nm.n)
		case !anyTailnet(mh.Addrs):
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, nm.n, addrs(L, mh)))
			mihomoNoAnswer = append(mihomoNoAnswer, nm.n)
		default:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, nm.n, addrs(L, mh)))
		}
	}

	// Resolver configuration: a scoped resolver for the tailnet suffix
	// pointing at 100.100.100.100, and reverse zones for 100.x.
	searchFake := false
	if rs, err := env.Resolvers(ctx); err == nil {
		// Did the system ask for "nas.<search domain>" and get a fake-ip?
		if len(shortFake) > 0 {
			for _, d := range SearchDomains(rs) {
				n := shortFake[0] + "." + strings.Trim(d, ".")
				if mh, err := env.LookupMihomo(ctx, n); err == nil && anyIn(mh.Addrs, fake) {
					res.Evidence = append(res.Evidence, fmt.Sprintf(L.evMihomo, n, addrs(L, mh)+"  ← fake-ip"))
					searchFake = true
					break
				}
			}
		}
		suffixOK, reverse := false, 0
		for _, rv := range rs {
			toQuad := false
			for _, ns := range rv.Nameservers {
				if ns == QuadAddr.String() || ns == QuadAddrV6.String() {
					toQuad = true
				}
			}
			if !toQuad {
				continue
			}
			if rv.Domain == ts.MagicDNSSuffix || rv.Domain == "ts.net" {
				suffixOK = true
			}
			if strings.HasSuffix(rv.Domain, ".100.in-addr.arpa") {
				reverse++
			}
		}
		res.Evidence = append(res.Evidence, fmt.Sprintf(L.evResolverCfg, ts.MagicDNSSuffix, yesNo(L, suffixOK), reverse))
		// Without that resolver the names can still arrive through mihomo
		// (Tailscale's DNS off, the system DNS at mihomo or hijacked by its
		// TUN): it only matters when a name fails, and a fake-ip says the
		// query did reach mihomo, whose config is then what to fix.
		if !suffixOK && len(sysFail) > 0 && !sysFake {
			sysFail = append(sysFail, ts.MagicDNSSuffix+" resolver")
			noResolver = true
		}
	}
	if cfg != nil {
		for _, k := range []string{"+." + strings.Trim(ts.MagicDNSSuffix, "."), "+.ts.net", "*"} {
			if pol, ok := cfg.DNS.NameserverPolicy[k]; ok {
				res.Evidence = append(res.Evidence, fmt.Sprintf(L.evPolicy, k, strings.Join(pol, ", ")))
			}
		}
	}

	switch {
	case len(sysFail) > 0:
		res.Status = StatusFail
		res.Summary = fmt.Sprintf(L.msgMagicSysFail, strings.Join(uniq(sysFail), ", "))
		res.Fix = &FixHint{Text: L.fixMagicSys, AutoFix: FixCoexist}
		if noResolver {
			res.because(ReasonMagicNoResolver)
			res.Fix.AutoFix = ""
		}
		if searchFake && len(shortFake) == len(sysFail) {
			res.because(ReasonMagicSearch)
		} else {
			res.because(ReasonMagicSystem)
		}
	case len(mihomoFake) > 0 || len(mihomoNoAnswer) > 0:
		res.Status = StatusWarn
		var parts []string
		if len(mihomoFake) > 0 {
			parts = append(parts, fmt.Sprintf(L.msgMagicMihomoFake, strings.Join(mihomoFake, ", ")))
		}
		if len(mihomoNoAnswer) > 0 {
			parts = append(parts, fmt.Sprintf(L.msgMagicMihomoNone, strings.Join(mihomoNoAnswer, ", ")))
		}
		res.Summary = strings.Join(parts, "；")
		fix := L.fixMagicMihomo
		if cfg != nil {
			pol := cfg.DNS.NameserverPolicy["+."+strings.Trim(ts.MagicDNSSuffix, ".")]
			if len(pol) == 0 {
				pol = cfg.DNS.NameserverPolicy["+.ts.net"]
			}
			if len(pol) == 1 && pol[0] == "system" {
				fix = L.fixMagicSystemLoop + fix
			}
		}
		res.Fix = &FixHint{Text: fix, AutoFix: FixCoexist}
		res.because(ReasonMagicMihomo)
	}
	return res
}

func anyIn(as []netip.Addr, p netip.Prefix) bool {
	for _, a := range as {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func anyTailnet(as []netip.Addr) bool {
	for _, a := range as {
		if TailnetV4.Contains(a) || TailnetV6.Contains(a) {
			return true
		}
	}
	return false
}

func addrs(L *texts, a DNSAnswer) string {
	if len(a.Addrs) == 0 {
		if a.Rcode == "" {
			return L.evEmpty
		}
		return a.Rcode + " " + L.evEmpty
	}
	var s []string
	for _, x := range a.Addrs {
		s = append(s, x.String())
	}
	return strings.Join(s, ", ")
}

func yesNo(L *texts, b bool) string {
	if b {
		return L.labelYes
	}
	return L.labelNo
}

// ---------------------------------------------------------------------------

// PeerNames: tailnet short names written in rules match current peers.
type PeerNames struct{}

func (PeerNames) ID() string            { return "peer-short-names" }
func (c PeerNames) Title() string       { return c.title(&zhTexts) }
func (PeerNames) title(L *texts) string { return L.titlePeerNames }
func (PeerNames) Platforms() []string   { return AllPlatforms }

func (PeerNames) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	ts, r := runningTailscale(ctx, env)
	if r != nil {
		return *r
	}
	if !ts.MagicDNS {
		return skipText(L.msgMagicDNSOff) // short names lead nowhere
	}
	rules, src, err := mihomoRules(ctx, env)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	inRules := map[string]bool{}
	for _, ru := range rules {
		if ru.Type == "DOMAIN" && ru.Target == "DIRECT" && ru.Payload != "" && !strings.Contains(ru.Payload, ".") {
			inRules[strings.ToLower(ru.Payload)] = true
		}
	}
	peers := map[string]bool{}
	for _, p := range append([]TailscalePeer{ts.Self}, ts.Peers...) {
		if s := strings.ToLower(p.ShortName()); s != "" {
			peers[s] = true
		}
	}
	var missing, stale []string
	for p := range peers {
		if !inRules[p] {
			missing = append(missing, p)
		}
	}
	for p := range inRules {
		if !peers[p] {
			stale = append(stale, p)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	res := Result{Status: StatusOK, Summary: fmt.Sprintf(L.msgNamesOK, len(peers))}
	res.Evidence = append(res.Evidence,
		fmt.Sprintf(L.evNamesPeers, strings.Join(sortedKeys(peers), ", ")),
		fmt.Sprintf(L.evNamesRules, src, strings.Join(sortedKeys(inRules), ", ")))
	if len(inRules) == 0 {
		res.Status = StatusWarn
		res.Summary = L.msgNamesNone
		res.Fix = &FixHint{Text: L.fixNames, AutoFix: FixCoexist}
		res.because(ReasonNamesNone)
		return res
	}
	if len(stale) > 0 { // a rule for a device that is gone harms nothing
		res.Evidence = append(res.Evidence, fmt.Sprintf(L.msgNamesStale, strings.Join(stale, ", ")))
	}
	if len(missing) > 0 {
		res.Status = StatusWarn
		res.Summary = fmt.Sprintf(L.msgNamesMissing, strings.Join(missing, ", "))
		res.Fix = &FixHint{Text: L.fixNames, AutoFix: FixCoexist}
		res.because(ReasonNamesOutdated)
	}
	return res
}

func sortedKeys(m map[string]bool) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

// ---------------------------------------------------------------------------

// ConnectedDevices are the interfaces whose link carries traffic now
// (sysdns.LinkConnected): a network service counts for the system-dns
// verdict only while it is enabled and its device is one of them, the
// same rule dns.status applies (sysdns.Counted).
func ConnectedDevices(ctx context.Context, env Env) map[string]bool {
	ifs, _ := env.Interfaces(ctx)
	out := map[string]bool{}
	for _, i := range ifs {
		if sysdns.LinkConnected(i.Up, i.Active, i.Addrs) {
			out[i.Name] = true
		}
	}
	return out
}

// SystemDNS: every connected network service resolves through mihomo.
type SystemDNS struct{}

func (SystemDNS) ID() string            { return "system-dns" }
func (c SystemDNS) Title() string       { return c.title(&zhTexts) }
func (SystemDNS) title(L *texts) string { return L.titleSystemDNS }
func (SystemDNS) Platforms() []string   { return AllPlatforms }

func (SystemDNS) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	G := dnsGuardFor(L)
	cfg, err := env.MihomoConfig(ctx)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	if !cfg.DNS.Enable {
		return skipText(L.msgMihomoDNSOff)
	}
	listen := hostOf(cfg.DNS.Listen)
	// The one definition of "resolves through mihomo" (core/sysdns), the
	// same the helper's dns.point and its DNS watchdog use.
	mihomo := sysdns.MihomoAddrs(listen, env.Platform())
	tun, _, terr := tunConfig(ctx, env)
	hijack := hijacksAll53(tun)
	guard := dnsGuard(ctx, env)

	svcs, err := env.NetworkServices(ctx)
	if r, ok := unsupportedErr(ctx, env, err); ok {
		return r
	}
	if err != nil {
		return Result{Status: StatusFail, Summary: fmt.Sprintf(L.msgReadFailed, "network services", err), Reasons: []string{ReasonReadFailed}}
	}
	// Only connected services count: the one rule dns.status and the
	// setup share (sysdns.LinkConnected, ConnectedDevices).
	active := ConnectedDevices(ctx, env)
	// The default resolver shows what DHCP handed out for services without
	// manual DNS.
	var defaultNS []string
	if rs, err := env.Resolvers(ctx); err == nil {
		for _, rv := range rs {
			if rv.Domain == "" && !rv.Scoped && len(rv.Nameservers) > 0 {
				defaultNS = rv.Nameservers
				break
			}
		}
	}

	res := Result{Status: StatusOK, Summary: fmt.Sprintf(L.msgDNSOK, cfg.DNS.Listen)}
	if strings.TrimSpace(cfg.DNS.Listen) == "" {
		res.Summary = L.msgDNSOKNoListen
	}
	var bad, viaHijack, pointed, restored []string
	nActive := 0
	for _, s := range svcs {
		if s.Device == "" {
			continue // VPN services are covered by vpn-conflict
		}
		if !s.Enabled || !active[s.Device] {
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evSvcInactive, s.Name, s.Device))
			continue
		}
		nActive++
		servers, how := s.DNS, dnsSourceLabel(L, s)
		if len(servers) == 0 {
			servers = defaultNS
		}
		line := fmt.Sprintf(L.evSvc, s.Name, s.Device, strings.Join(servers, ", "), how)
		if sysdns.PointsAt(servers, mihomo) {
			pointed = append(pointed, s.Name)
			if guard != nil && slices.Contains(guard.Unprotected, s.Name) {
				line += "  ← " + G.evNoBackup
			}
			res.Evidence = append(res.Evidence, line)
			continue
		}
		if guard != nil && slices.Contains(guard.Restored, s.Name) {
			// Off mihomo on purpose: the watchdog put the earlier DNS back
			// while mihomo does not answer, and points it back later.
			res.Evidence = append(res.Evidence, line+"  ← "+G.evRestored)
			restored = append(restored, s.Name)
			continue
		}
		// Not pointing at mihomo: dns-hijack only catches queries that enter
		// the TUN, i.e. not to servers in route-exclude-address.
		excluded := false
		for _, ns := range servers {
			if a, err := netip.ParseAddr(ns); err == nil && inAny(tun.RouteExcludeAddress, a) {
				excluded = true
			}
		}
		if hijack && !excluded {
			res.Evidence = append(res.Evidence, line+"  ← "+L.evHijackCovers)
			viaHijack = append(viaHijack, s.Name)
		} else {
			if excluded {
				line += "  ← " + L.evExcludedDNS
			}
			res.Evidence = append(res.Evidence, line)
			bad = append(bad, s.Name)
		}
	}
	if len(viaHijack)+len(bad) > 0 && terr == nil && tun.Enable {
		// The settings only suggest where queries go; ask.
		switch name, got := systemThroughMihomo(ctx, env, cfg); got {
		case StatusOK:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evDNSReaches, name))
			viaHijack = nil
			if nActive == 1 { // the answer is about the default connection
				bad = nil
			}
			res.Summary = L.msgDNSCaught
		case StatusFail:
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evDNSMisses, name))
			bad, viaHijack = append(bad, viaHijack...), nil
		default:
			if rl, err := env.RouteGet(ctx, "1.1.1.1"); len(viaHijack) > 0 && env.Platform() == Linux &&
				err == nil && isMihomoTUN(Linux, rl.Interface, tun) {
				// Policy routing takes port 53 into the TUN, on-link
				// servers too, while the TUN has the default route.
				res.Summary = L.msgDNSCaught
				viaHijack = nil
			}
		}
	}
	if len(bad) > 0 && len(pointed)+len(restored) == 0 && terr == nil && !tun.Enable {
		// Apps that use the proxy port hand it names; nothing else is
		// meant to go through mihomo.
		return Result{Status: StatusSkip, Summary: L.msgDNSTUNOff, Evidence: res.Evidence}
	}
	if len(defaultNS) > 0 {
		res.Evidence = append(res.Evidence, fmt.Sprintf(L.evDefaultResolver, strings.Join(defaultNS, ", ")))
	}
	var unprotected []string
	if guard != nil {
		for _, n := range pointed {
			if slices.Contains(guard.Unprotected, n) {
				unprotected = append(unprotected, n)
			}
		}
	}
	// Only asked when something depends on mihomo's DNS.
	down := (len(pointed) > 0 || len(restored) > 0) && mihomoDown(ctx, env)

	// Reasons in order of weight; the first one sets the summary and fix.
	set := func(st Status, summary string, fix *FixHint, reason string) {
		if res.Reasons == nil {
			res.Summary, res.Fix = summary, fix
		}
		res.Status = Worse(res.Status, st)
		res.because(reason)
	}
	restart := &FixHint{Text: G.fixRestart, AutoFix: FixRestartMihomo}
	pointFix := &FixHint{Text: dnsFixText(L, env.Platform(), listen), AutoFix: FixSystemDNS}
	if len(pointed) > 0 && down {
		// Every lookup on the machine goes to a resolver that is gone.
		set(StatusFail, fmt.Sprintf(G.msgDown, strings.Join(pointed, ", ")), restart, ReasonDNSMihomoDown)
		if len(unprotected) == 0 && guard != nil {
			res.Evidence = append(res.Evidence, G.evWatchdogWill)
		}
	}
	if len(bad) > 0 {
		set(StatusFail, fmt.Sprintf(L.msgDNSBad, strings.Join(bad, ", ")), pointFix, ReasonDNSNotMihomo)
	}
	if len(restored) > 0 {
		st, msg := StatusWarn, G.msgRestoredBack
		if down {
			st, msg = StatusFail, G.msgRestored
		}
		set(st, fmt.Sprintf(msg, strings.Join(restored, ", ")), restart, ReasonDNSRestored)
	}
	if len(viaHijack) > 0 {
		set(StatusWarn, fmt.Sprintf(L.msgDNSHijack, strings.Join(viaHijack, ", ")), pointFix, ReasonDNSViaHijack)
	}
	if len(unprotected) > 0 {
		// Nothing recorded to put back: when mihomo stops, the watchdog
		// cannot restore these and the machine loses DNS.
		set(StatusWarn, fmt.Sprintf(G.msgNoBackup, strings.Join(unprotected, ", ")),
			&FixHint{Text: G.fixBackup, AutoFix: FixDNSBackup}, ReasonDNSNoBackup)
	}
	if res.Reasons == nil && nActive == 0 {
		// Offline: nothing to check, nothing to fix here.
		res.Status = StatusSkip
		res.Summary = L.msgDNSNoActive
	}
	return res
}

// systemThroughMihomo looks a public name up as an app would: with fake-ip
// on, a fake address back proves the query reached mihomo (StatusOK), a real
// one that it did not (StatusFail). StatusSkip: it cannot tell. Names the
// user keeps off fake-ip are passed over.
func systemThroughMihomo(ctx context.Context, env Env, cfg *MihomoConfig) (string, Status) {
	if !strings.EqualFold(cfg.DNS.EnhancedMode, "fake-ip") {
		return "", StatusSkip
	}
	fake := fakeIPRange(cfg)
	for _, n := range []string{"www.gstatic.com", "one.one.one.one"} {
		if mh, err := env.LookupMihomo(ctx, n); err != nil || !anyIn(mh.Addrs, fake) {
			continue
		}
		sys, err := env.LookupSystem(ctx, n)
		switch {
		case err != nil || len(sys.Addrs) == 0:
			return n, StatusSkip
		case anyIn(sys.Addrs, fake):
			return n, StatusOK
		}
		return n, StatusFail
	}
	return "", StatusSkip
}

// dnsSourceLabel says where a service's DNS servers come from. Without a
// DNSSource (macOS) configured servers are manual and none means DHCP.
func dnsSourceLabel(L *texts, s NetworkService) string {
	switch s.DNSSource {
	case DNSSourceManual:
		return L.labelManual
	case DNSSourceAuto:
		return L.labelDHCP
	case DNSSourceMixed:
		return L.labelMixed
	case DNSSourceUnknown:
		return L.labelLinkDNS
	case DNSSourceGlobal:
		return L.labelGlobalDNS
	}
	if len(s.DNS) == 0 {
		return L.labelDHCP
	}
	return L.labelManual
}

// dnsFixText is the system-dns fix hint in the platform's own tools.
func dnsFixText(L *texts, platform, listen string) string {
	switch platform {
	case Linux:
		return fmt.Sprintf(L.fixDNSLinux, listen, listen, listen)
	case Windows:
		return fmt.Sprintf(L.fixDNSWindows, listen, listen)
	}
	return fmt.Sprintf(L.fixDNS, listen)
}

// ---------------------------------------------------------------------------

// VPNConflict: no other VPN holds the default route, and no exit node.
type VPNConflict struct{}

func (VPNConflict) ID() string            { return "vpn-conflict" }
func (c VPNConflict) Title() string       { return c.title(&zhTexts) }
func (VPNConflict) title(L *texts) string { return L.titleVPNConflict }
func (VPNConflict) Platforms() []string   { return AllPlatforms }

func (VPNConflict) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	res := Result{Status: StatusOK, Summary: L.msgVPNOK}
	var problems []string
	fail := func(s Status, msg, cause string) {
		res.Status = Worse(res.Status, s)
		problems = append(problems, msg)
		res.Causes = append(res.Causes, cause)
		res.because(causeReason[cause])
	}

	tun, _, terr := tunConfig(ctx, env)
	rl, rerr := env.RouteGet(ctx, "1.1.1.1")
	// While mihomo's TUN holds the default route, a connected VPN only
	// takes its own networks: they get along. A bare "utun" does not say
	// whose tunnel it is.
	holds := terr == nil && rerr == nil && tun.Enable && tun.Device != "utun" && isMihomoTUN(env.Platform(), rl.Interface, tun)

	if vpns, err := env.VPNs(ctx); errors.Is(err, ErrNotSupported) {
		// No VPN list on this platform: the routes below still tell.
	} else if err != nil {
		res.Evidence = append(res.Evidence, fmt.Sprintf(L.msgReadFailed, "VPN list", err))
		res.Status = Worse(res.Status, StatusWarn)
		res.because(ReasonReadFailed)
	} else {
		for _, v := range vpns {
			line := fmt.Sprintf("%s [%s] %s", v.Name, v.BundleID, v.Status)
			isTS := strings.HasPrefix(v.BundleID, "io.tailscale.")
			switch {
			case v.Connected() && holds:
				line += "  ← " + L.evVPNBeside
			case v.Connected() && isTS:
				fail(StatusWarn, fmt.Sprintf(L.msgVPNTailscaleNE, v.Name), CauseTSNE)
				line += "  ← " + L.evTSNE
			case v.Connected():
				fail(StatusFail, fmt.Sprintf(L.msgVPNConnected, v.Name), CauseOtherVPN)
				line += "  ← " + L.evConnected
			}
			res.Evidence = append(res.Evidence, line)
		}
		if len(vpns) == 0 {
			res.Evidence = append(res.Evidence, L.evNoVPN)
		}
	}

	if ts, err := env.Tailscale(ctx); err == nil && ts.BackendState == "Running" {
		if ts.ExitNode != nil {
			msg := fmt.Sprintf(L.msgExitNode, ts.ExitNode.HostName)
			if env.Settings().AllowExitNode {
				fail(StatusWarn, msg, CauseExitNode)
			} else {
				fail(StatusFail, msg, CauseExitNode)
			}
		} else {
			res.Evidence = append(res.Evidence, L.evNoExitNode)
		}
	}

	// Who holds the default route? Expect mihomo's TUN when it is enabled.
	if rerr == nil && !(terr == nil && inAny(tun.RouteExcludeAddress, netip.MustParseAddr("1.1.1.1"))) {
		line := fmt.Sprintf(L.evDefaultRoute, rl.Interface)
		if env.Platform() == Linux {
			if st, msg := linuxDefaultRoute(L, rl.Interface, tun, terr == nil); st != StatusOK {
				line += "  ← " + L.evNotMihomoTUN
				fail(st, msg, CauseOtherTUN)
			}
		} else if env.Platform() == Windows {
			if st, msg := windowsDefaultRoute(L, rl, tun, terr == nil); st != StatusOK {
				line += "  ← " + L.evNotMihomoTUN
				fail(st, msg, CauseOtherTUN)
			}
		} else if tun.Device == "utun" {
			// A bare "utun" (read from the config file when the controller
			// does not answer) lets macOS pick the number: the real name
			// is unknown, so there is nothing to compare.
		} else if terr == nil && tun.Enable && tun.Device != "" && rl.Interface != tun.Device && strings.HasPrefix(rl.Interface, "utun") {
			line += "  ← " + L.evNotMihomoTUN
			fail(StatusFail, fmt.Sprintf(L.msgOtherTUN, rl.Interface), CauseOtherTUN)
		} else if terr == nil && tun.Enable && tun.Device != "" && rl.Interface != tun.Device {
			line += "  ← " + L.evNotMihomoTUN
			fail(StatusWarn, fmt.Sprintf(L.msgTUNNotDefault, tun.Device, rl.Interface), CauseRoute)
		}
		res.Evidence = append(res.Evidence, line)
	}

	if len(problems) > 0 {
		res.Summary = strings.Join(problems, "；")
		res.Fix = &FixHint{Text: L.fixVPN}
		if len(res.Causes) == 1 && res.Causes[0] == CauseExitNode {
			res.Fix.AutoFix = FixExitNodeOff
		}
	}
	return res
}

// linuxTunnelPrefixes name the tunnel devices of common VPNs on Linux:
// OpenVPN/generic tun and tap, WireGuard (wg-quick, NetworkManager),
// PPP-based VPNs, strongSwan/libreswan, and vendor clients.
var linuxTunnelPrefixes = []string{"tun", "tap", "wg", "ppp", "ipsec", "vti", "xfrm", "nordlynx", "proton", "mullvad", "cscotun", "gpd", "utun"}

// linuxDefaultRoute judges the interface holding the default route on
// Linux. Another tunnel there (anything that is neither mihomo's TUN nor
// tailscaled's tailscale*) takes traffic away from mihomo: fail, even when
// mihomo's TUN is off. mihomo's TUN not holding it otherwise is a warning,
// as on macOS. haveTUN is false when the mihomo state could not be read.
func linuxDefaultRoute(L *texts, iface string, tun TUNConfig, haveTUN bool) (Status, string) {
	mihomoDev := tun.Device
	isMihomo := iface == mihomoDev
	if mihomoDev == "" {
		// mihomo's default TUN name on Linux: Meta, or Meta1, ... when taken.
		mihomoDev, isMihomo = "Meta", strings.HasPrefix(iface, "Meta")
	}
	if iface == "" || (haveTUN && tun.Enable && isMihomo) || strings.HasPrefix(iface, "tailscale") {
		return StatusOK, ""
	}
	for _, p := range linuxTunnelPrefixes {
		if strings.HasPrefix(iface, p) {
			return StatusFail, fmt.Sprintf(L.msgOtherTUN, iface)
		}
	}
	if haveTUN && tun.Enable {
		return StatusWarn, fmt.Sprintf(L.msgTUNNotDefault, mihomoDev, iface)
	}
	return StatusOK, ""
}

// RouteFlagTunnel marks, in RouteLookup.Flags, a route whose interface is a
// tunnel adapter (Windows: if-type TUNNEL/PPP/PROP_VIRTUAL, or a known VPN
// driver such as Wintun, WireGuard or TAP-Windows).
const RouteFlagTunnel = "tunnel"

// windowsTailscaleAdapter is the name of the official client's wintun
// adapter.
const windowsTailscaleAdapter = "Tailscale"

// windowsDefaultRoute judges the adapter holding the default route on
// Windows, like linuxDefaultRoute, but tunnel-ness comes from the Env
// (RouteFlagTunnel) instead of the device name: Windows adapters carry
// friendly names the user can change. mihomo's TUN is tun.device, else
// "Meta" (Meta1, ... when taken).
func windowsDefaultRoute(L *texts, rl RouteLookup, tun TUNConfig, haveTUN bool) (Status, string) {
	iface := rl.Interface
	mihomoDev := tun.Device
	isMihomo := iface == mihomoDev
	if mihomoDev == "" {
		mihomoDev, isMihomo = "Meta", strings.HasPrefix(iface, "Meta")
	}
	if iface == "" || (haveTUN && tun.Enable && isMihomo) || iface == windowsTailscaleAdapter {
		return StatusOK, ""
	}
	tunnel := false
	for _, f := range rl.Flags {
		if f == RouteFlagTunnel {
			tunnel = true
		}
	}
	// mihomo's TUN while mihomo is not readable is not "another VPN".
	if tunnel && !isMihomo {
		return StatusFail, fmt.Sprintf(L.msgOtherTUN, iface)
	}
	if haveTUN && tun.Enable && !isMihomo {
		return StatusWarn, fmt.Sprintf(L.msgTUNNotDefault, mihomoDev, iface)
	}
	return StatusOK, ""
}

// ---------------------------------------------------------------------------

// LeakGuard: sensitive proxy groups never end at DIRECT.
type LeakGuard struct{}

func (LeakGuard) ID() string            { return "leak-guard" }
func (c LeakGuard) Title() string       { return c.title(&zhTexts) }
func (LeakGuard) title(L *texts) string { return L.titleLeakGuard }
func (LeakGuard) Platforms() []string   { return AllPlatforms }

func (LeakGuard) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	rt, err := env.MihomoRuntime(ctx)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	groups := env.Settings().SensitiveGroups
	if len(groups) == 0 {
		return skipText(L.msgNoSensitive)
	}
	// Groups nobody chose are a guess: only the ones there count, and only
	// for what happens now.
	guessed := env.Settings().GroupsGuessed
	if guessed {
		groups = slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return !rt.Proxies[g].IsGroup() })
		if len(groups) == 0 {
			return skipText(L.msgNoSensitive)
		}
	}
	res := Result{Status: StatusOK, Summary: fmt.Sprintf(L.msgLeakOK, strings.Join(groups, ", "))}
	var fails, warns []string
	// Outside rule mode everything leaves through one place: a leak only
	// when that is this machine's own network, and the user's choice.
	if m := strings.ToLower(rt.Configs.Mode); m == "global" || m == "direct" {
		ch := []string{"DIRECT"}
		if m == "global" {
			ch = followNow(rt.Proxies, "GLOBAL")
		}
		res.Evidence = append(res.Evidence, m+": "+strings.Join(ch, " → "))
		if final := ch[len(ch)-1]; final == "DIRECT" || rt.Proxies[final].Type == "Direct" {
			warns = append(warns, fmt.Sprintf(L.msgLeakMode, rt.Configs.Mode))
			res.because(ReasonLeakMode)
		}
	}
	var leaky []string // the groups leak guard's override should cover
	for _, g := range groups {
		p, ok := rt.Proxies[g]
		if !ok || !p.IsGroup() {
			warns = append(warns, fmt.Sprintf(L.msgLeakNoGroup, g))
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.msgLeakNoGroup, g))
			res.because(ReasonLeakNoGroup)
			continue
		}
		// Follow the current selection down to a real proxy.
		chain := followNow(rt.Proxies, g)
		final := chain[len(chain)-1]
		cur := rt.Proxies[final]
		line := fmt.Sprintf(L.evLeakChain, strings.Join(chain, " → "))
		if final == "DIRECT" || cur.Type == "Direct" {
			line += "  ← " + L.evLeakDirect
			if guessed {
				warns = append(warns, fmt.Sprintf(L.msgLeakSelected, g))
			} else {
				fails = append(fails, fmt.Sprintf(L.msgLeakSelected, g))
			}
			res.because(ReasonLeakSelected)
			leaky = append(leaky, g)
		}
		res.Evidence = append(res.Evidence, line)

		// Can the group reach DIRECT, automatically or by selection?
		auto, manual := directPaths(rt.Proxies, g, map[string]bool{})
		if len(auto) > 0 && !guessed {
			res.because(ReasonLeakMayGo)
			leaky = append(leaky, g)
			for _, a := range auto {
				warns = append(warns, fmt.Sprintf(L.msgLeakAuto, g, a))
			}
		}
		for _, a := range auto {
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evLeakAuto, a))
		}
		for _, m := range manual {
			// Only the user can pick it: worth knowing, not a problem.
			res.Evidence = append(res.Evidence, fmt.Sprintf(L.evLeakManual, m))
		}
	}
	switch {
	case len(fails) > 0:
		res.Status = StatusFail
		res.Summary = strings.Join(append(fails, warns...), "；")
		res.Fix = &FixHint{Text: L.fixLeak, AutoFix: FixLeakGuard, Param: strings.Join(uniq(leaky), ",")}
	case len(warns) > 0:
		res.Status = StatusWarn
		res.Summary = strings.Join(warns, "；")
		res.Fix = &FixHint{Text: L.fixLeak, AutoFix: FixLeakGuard, Param: strings.Join(uniq(leaky), ",")}
	}
	return res
}

// directPaths lists the paths from group g to DIRECT. A path is "auto" when
// every group on it picks members by itself (url-test, fallback,
// load-balance), so mihomo may switch to DIRECT without the user; otherwise
// it is "manual" (a selector the user could set to DIRECT).
func directPaths(px map[string]MihomoProxy, g string, seen map[string]bool) (auto, manual []string) {
	if seen[g] {
		return nil, nil
	}
	seen[g] = true
	p := px[g]
	autoGroup := p.Type != "Selector"
	for _, m := range p.All {
		mp, known := px[m]
		isDirect := m == "DIRECT" || (known && mp.Type == "Direct")
		switch {
		case isDirect && autoGroup:
			auto = append(auto, g+" → "+m)
		case isDirect:
			manual = append(manual, g+" → "+m)
		case known && mp.IsGroup():
			a, mn := directPaths(px, m, seen)
			for _, x := range a {
				if autoGroup {
					auto = append(auto, g+" → "+x)
				} else {
					manual = append(manual, g+" → "+x)
				}
			}
			for _, x := range mn {
				manual = append(manual, g+" → "+x)
			}
		}
	}
	return auto, manual
}

// ---------------------------------------------------------------------------

// Controller: the external controller listens on localhost and has a secret.
type Controller struct{}

func (Controller) ID() string            { return "controller-security" }
func (c Controller) Title() string       { return c.title(&zhTexts) }
func (Controller) title(L *texts) string { return L.titleController }
func (Controller) Platforms() []string   { return AllPlatforms }

func (Controller) Run(ctx context.Context, env Env) Result {
	L := tx(ctx)
	cfg, err := env.MihomoConfig(ctx)
	if err != nil {
		return skipMihomo(ctx, err)
	}
	if cfg.ExternalController == "" {
		return Result{Status: StatusOK, Summary: L.msgCtlDisabled}
	}
	res := Result{Status: StatusOK, Summary: L.msgCtlOK}
	host := hostOf(cfg.ExternalController)
	res.Evidence = append(res.Evidence,
		fmt.Sprintf("external-controller: %s", cfg.ExternalController),
		fmt.Sprintf("secret: %s", map[bool]string{true: L.evSecretSet, false: L.evSecretEmpty}[cfg.SecretSet]))
	var problems []string
	if !isLoopbackHost(host) {
		res.Status = StatusFail
		if cfg.SecretSet {
			res.Status = StatusWarn // open to the network, behind its secret
		}
		problems = append(problems, fmt.Sprintf(L.msgCtlExposed, host))
		res.because(ReasonCtlExposed)
	}
	if !cfg.SecretSet {
		res.Status = Worse(res.Status, StatusWarn)
		problems = append(problems, L.msgCtlNoSecret)
		res.because(ReasonCtlNoSecret)
	}
	if rt, err := env.MihomoRuntime(ctx); err == nil && !rt.AuthUsed {
		res.Evidence = append(res.Evidence, L.evCtlNoAuth)
	}
	if len(problems) > 0 {
		res.Summary = strings.Join(problems, "；")
		res.Fix = &FixHint{Text: L.fixCtl, AutoFix: FixController}
		if _, port, err := net.SplitHostPort(cfg.ExternalController); err == nil {
			res.Fix.Param = port
		}
	}
	return res
}
