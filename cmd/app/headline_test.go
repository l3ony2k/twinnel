package main

import (
	"strings"
	"testing"

	"github.com/l3ony2k/twinnel/core/health"
	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// The overview and the health page word one health report the same way.
func TestHealthHeadlineMatchesOverview(t *testing.T) {
	over := i18n.F(i18n.T.ReasonHealthFail, 2)
	s := status.Snapshot{Level: status.LevelError, Reasons: []status.Reason{{Level: status.LevelError, Text: over, Health: true}}}
	page := i18n.T.HealthCount(2, 0, false) // what healthReasonShort words
	head, rest := levelHeadline(s)
	// The page's title already says 健康检查 (R-unslop-29): its headline is
	// the overview's without the subject, the same count.
	if head != over || len(rest) != 0 || page != "2 项失败" || !strings.HasSuffix(over, page) {
		t.Fatalf("overview %q %v, page %q", head, rest, page)
	}
	s.Reasons = append(s.Reasons, status.Reason{Level: status.LevelError, Text: "x"})
	if head, rest = levelHeadline(s); head != i18n.T.StatusError || len(rest) != 2 {
		t.Fatalf("mixed causes: %q %v", head, rest)
	}
}

// One health number everywhere (U5): the sidebar badge, the overview's
// reason and the health page's headline say the same count for one
// snapshot, here 3 failures and 2 warnings: 5, split in words.
func TestHealthBadgeEqualsHeadline(t *testing.T) {
	rep := &health.Report{}
	for _, st := range []health.Status{health.StatusFail, health.StatusFail, health.StatusFail, health.StatusWarn, health.StatusWarn, health.StatusOK} {
		rep.Checks = append(rep.Checks, health.CheckReport{Result: health.Result{Status: st}})
	}
	s := status.Snapshot{Loaded: true, Health: status.Health{Report: rep}}
	status.Evaluate(&s)
	n, _ := s.HealthBadge()
	r, _ := healthReason(s)
	page := healthReasonShort(r) // what healthSummary draws
	if n != 5 || page != "5 项需要处理：3 项失败、2 项警告" {
		t.Fatalf("badge %d, page %q", n, page)
	}
	if healthReasonIcon(r) != iconError {
		t.Error("failures in the number without ⊗")
	}
	sections := navSections(0, n, toneAlert)
	if got := sections[0].items[3].count; got != 5 {
		t.Errorf("health row count %d", got)
	}
}
