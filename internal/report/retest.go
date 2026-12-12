package report

import (
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
)

// VerifyRetestSubjects checks the actual failing targets from earlier samples.
// A successful test of an unrelated URL or provider cannot prove a repair.
// This enriches the review timeline, without changing the check verdict.
func VerifyRetestSubjects(current *ReleaseResult, target RunSnapshot, prior []ReleaseResult) {
	if len(prior) == 0 {
		return
	}
	e := indexRun(target)
	allowed := map[[2]string]bool{}
	if target.ProviderPolicy != nil {
		for _, p := range target.ProviderPolicy.Decisions {
			if (p.Intent == "wanted" || p.Intent == "excluded") && p.Verdict == "matches" && (p.State == "allowed" || p.State == "restricted") {
				allowed[[2]string{releaseKey(p.URL), p.Product + "/" + p.Purpose + "/" + p.Intent}] = true
			}
		}
	}
	for index := range current.Routes {
		d := &current.Routes[index]
		key := releaseKey(d.Target.URL)
		if _, ok := e.pages[key]; !ok || !e.observedSuccess(key) || redirected(e.attempts[key]) {
			continue
		}
		seen := map[[2]string]bool{}
		for _, earlier := range prior {
			if index >= len(earlier.Routes) || earlier.Routes[index].Path != d.Path {
				continue
			}
			for _, old := range earlier.Routes[index].Findings {
				k := [2]string{old.Code, old.Subject}
				if seen[k] || old.Subject == "" {
					continue
				}
				seen[k] = true
				resolved := false
				switch old.Code {
				case extract.IssueCodeBrokenInternalLink:
					dest := old.Subject
					if strings.HasPrefix(dest, "/") {
						dest = current.Target.Origin + dest
					}
					_, linked := e.links[key][dest]
					// Only a complete source can establish removal. A retained
					// destination needs its own successful attempt in this run.
					if !linked {
						resolved = target.Dispositions[key] == "evaluated"
					} else if _, attempted := e.attempts[dest]; attempted {
						resolved = e.observedSuccess(dest)
					}
				case "provider_policy_mismatch":
					resolved = allowed[[2]string{policyKey(key), old.Subject}]
				}
				if resolved {
					if d.ResolvedSubjects == nil {
						d.ResolvedSubjects = map[string][]string{}
					}
					d.ResolvedSubjects[old.Code] = append(d.ResolvedSubjects[old.Code], old.Subject)
				}
			}
		}
		for _, items := range d.ResolvedSubjects {
			slices.Sort(items)
		}
	}
}
