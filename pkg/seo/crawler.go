package seo

import "fmt"

// Blocked includes a refused starting address even when no page was saved there.
func (p AICrawlerPolicy) Blocked() bool {
	return p.StartBlocked || p.BlockedPages > 0 || p.Pages == 0 && !p.Unknown && !p.Allowed
}

// AccessKnown checks page counts when available. Older checks cover one path.
func (p AICrawlerPolicy) AccessKnown() bool {
	if p.Pages > 0 {
		// Earlier counts left Unknown set without a reason when the start
		// wasn't saved. An explicit failure still leaves the start unknown.
		return p.UnknownPages == 0 && (!p.Unknown || p.Reason == "")
	}
	return !p.Unknown
}

// AccessSummary puts confirmed blocks before gaps in the evidence.
func (p AICrawlerPolicy) AccessSummary() string {
	switch {
	case p.Pages > 0 && p.Blocked():
		state := "blocked on the starting page"
		if p.BlockedPages > 0 {
			state = fmt.Sprintf("blocked on %d of %d pages", p.BlockedPages, p.Pages)
		}
		if p.UnknownPages > 0 {
			state += fmt.Sprintf(" (%d unknown)", p.UnknownPages)
		}
		return state
	case p.Blocked():
		return "blocked"
	case !p.AccessKnown():
		return "unknown"
	default:
		return "allowed"
	}
}
