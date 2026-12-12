package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// These failures did not exist in the original baseline. Rechecking against
// the baseline alone cannot tell whether all later failure subjects were
// actually visited. Use real saved page, attempt, link and policy records.
func TestDeskRetestRequiresEveryFailedSubject(t *testing.T) {
	const origin = "https://example.org"
	const path = "/guide/"
	const guide = origin + path
	db, err := storage.Open(filepath.Join(t.TempDir(), "subjects.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("retest", "Retest", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, origin+"/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: guide, NormalizationVersion: normalize.Version, AcceptLanguage: "en", MaxDepth: 1, MaxURLs: 3, RespectRobots: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, mode := range []string{"baseline", "failed", "partial", "reversed", "fixed", "removed", "removed-all"} {
		run, err := db.CreateRun(site.ID, cfg)
		if err != nil {
			t.Fatal(err)
		}
		stamp := fmt.Sprintf("2026-01-%02d 00:00:00", i+1)
		if _, err = db.Conn().Exec("UPDATE runs SET state='completed',created_at=?,started_at=?,completed_at=? WHERE id=?", stamp, stamp, stamp, run.ID); err != nil {
			t.Fatal(err)
		}
		add := func(url string, status int, kind string) {
			t.Helper()
			h := seo.ResponseHop{Sequence: 1, Try: 1, RequestURL: url, StatusCode: status, ContentType: kind, Termination: "success"}
			a := storage.URLAttempt{RunID: run.ID, RawURL: url, NormalizedURL: url, FinalURL: url, AttemptNumber: 1, StatusCode: &status, ContentType: kind}
			if status >= 400 {
				a.ErrorType = string(seo.AttemptClientError)
				h.Termination = a.ErrorType
			}
			a.Hops = []seo.ResponseHop{h}
			if err := db.InsertAttempts([]storage.URLAttempt{a}); err != nil {
				t.Fatal(err)
			}
		}
		add(guide, 200, "text/html")
		targets := []string{origin + "/a", origin + "/b"}
		if mode == "removed" {
			targets = targets[:1]
		} else if mode == "removed-all" {
			targets = nil
		}
		if _, err = db.InsertPages([]storage.SavedPage{{RunID: run.ID, RawURL: guide, NormalizedURL: guide, StatusCode: 200, ContentType: "text/html", Title: "Example user guide", Lang: "en", InternalLinksCount: len(targets), Indexing: &seo.HTMLIndexing{}}}); err != nil {
			t.Fatal(err)
		}
		coverage := seo.CrawlCoverage{NormalizationVersion: normalize.Version, CompletionReason: "exhausted", Dispositions: map[string]string{guide: "evaluated"}}
		var links []storage.Link
		for _, dest := range targets {
			links = append(links, storage.Link{RunID: run.ID, SourceURL: guide, TargetURL: dest, TargetDomain: "example.org", IsInternal: true, AnchorText: "Download", Placement: "body"})
			switch {
			case mode == "failed":
				add(dest, 404, "text/plain")
				coverage.Dispositions[dest] = "failed"
			case mode == "partial" && dest == origin+"/b":
				coverage.Dispositions[dest] = "budget"
				coverage.CompletionReason = "budget"
			default:
				add(dest, 200, "application/pdf")
				coverage.Dispositions[dest] = "fetched"
			}
		}
		if _, err = db.InsertLinks(links); err != nil {
			t.Fatal(err)
		}
		if err = db.SaveCoverage(run.ID, coverage); err != nil {
			t.Fatal(err)
		}
		if mode == "baseline" {
			continue
		}
		search := seo.ProviderDecision{URL: guide, Product: "chatgpt", Purpose: "search", Intent: "wanted", State: "allowed", Verdict: "matches", Token: "OAI-SearchBot"}
		training := seo.ProviderDecision{URL: guide, Product: "chatgpt", Purpose: "training", Intent: "excluded", State: "restricted", Verdict: "matches", Token: "GPTBot"}
		switch mode {
		case "failed":
			search.State, search.Verdict = "restricted", "unexpected_denial"
			training.State, training.Verdict = "allowed", "unexpected_permission"
		case "partial":
			training.Intent, training.State, training.Verdict = "unspecified", "allowed", "review"
		case "reversed":
			// The same permission remains in force. Declaring it wanted
			// changes the owner's preference, not the underlying observation.
			training.Intent, training.State, training.Verdict = "wanted", "allowed", "matches"
		}
		registry := seo.ProviderRegistry()
		if err := db.SaveProviderPolicy(run.ID, seo.ProviderPolicySnapshot{RegistryVersion: "fixture", RegistryHash: seo.ProviderRegistryHash(registry), Registry: registry, AsOf: stamp[:10], Decisions: []seo.ProviderDecision{search, training}}); err != nil {
			t.Fatal(err)
		}
	}
	ro, err := storage.OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	svc := Service{DB: ro, Reevaluate: true}
	const day = "2026-01-07"
	p, err := NewPlan(1, config.ReleaseContract{Version: 1, Environment: "production", BaseOrigin: origin, TargetOrigin: origin, MinimumCoverage: 100, Routes: []config.ReleaseRoute{{Path: path, Owner: "Docs", Family: "Guide", Visibility: "public"}}}, day)
	if err != nil {
		t.Fatal(err)
	}
	build := func(id int64, p Plan) *Desk {
		t.Helper()
		target, err := svc.Run(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		d, err := svc.Build(target, raw)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	failed := build(2, p)
	for _, code := range []string{"broken_internal_link", "provider_policy_mismatch"} {
		t.Run(code, func(t *testing.T) {
			id := report.ReleaseControlID(origin, path, code)
			first, err := failed.Explain(id)
			if err != nil || first.State != "open" || len(first.Observations) != 1 || len(first.Observations[0].Evidence) != 2 {
				t.Fatalf("expected two distinct witnesses: %+v %v", first, err)
			}
			partial, history, err := svc.Retest(failed, id, 3, day, "")
			if err != nil || partial.State != "unverified" || len(partial.Observations) != 2 || len(partial.Observations[1].Gaps) == 0 {
				t.Fatalf("one successful subject cannot verify both: %+v %v", partial, err)
			}
			if code == "provider_policy_mismatch" {
				reversed, _, err := svc.Retest(failed, id, 4, day, "")
				if err != nil || reversed.State != "unverified" {
					t.Fatalf("reversing intent certified a repair: %+v %v", reversed, err)
				}
			}
			// Even after an intervening partial sample, a complete retest
			// under the original intent can verify all earlier subjects.
			fixed, _, err := svc.Retest(build(3, history), id, 5, day, "")
			if err != nil || fixed.State != "verified" || len(fixed.Observations) != 3 || len(fixed.Observations[2].Gaps) > 0 {
				t.Fatalf("full retest did not verify: %+v %v", fixed, err)
			}
			if code == "broken_internal_link" {
				for _, target := range []int64{6, 7} {
					removed, _, err := svc.Retest(failed, id, target, day, "")
					if err != nil || removed.State != "verified" {
						t.Fatalf("observed removal on run %d did not verify: %+v %v", target, removed, err)
					}
				}
			}
		})
	}
	t.Run("completion date and waiver expiry use the same UTC boundary", func(t *testing.T) {
		plan := p
		plan.AsOf = "2026-01-02"
		plan.Contract.Waivers = []config.ReleaseWaiver{{Path: path, Code: "broken_internal_link", Owner: "Editor", Reason: "Temporary exception", Expires: "2026-01-03"}}
		changeEnd := func(end string) {
			t.Helper()
			if _, err := db.Conn().Exec("UPDATE runs SET completed_at=? WHERE id=2", end); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { changeEnd("2026-01-02 00:00:00") })
		id := report.ReleaseControlID(origin, path, "broken_internal_link")
		changeEnd("2026-01-02T18:59:59-05:00")
		before, err := build(2, plan).Explain(id)
		if err != nil || before.State != "waived" || before.Expired {
			t.Fatalf("last second of waiver: %+v %v", before, err)
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		for _, end := range []string{"2026-01-02T19:00:00-05:00", "2026-01-01 23:59:59", "bad-end-time"} {
			changeEnd(end)
			target, err := svc.Run(2)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Build(target, raw); err == nil {
				t.Fatalf("accepted invalid or backdated completion %s", end)
			}
		}
		changeEnd("2026-01-02T19:00:00-05:00")
		plan.AsOf = "2026-01-03"
		expired, err := build(2, plan).Explain(id)
		if err != nil || expired.State != "open" || !expired.Expired {
			t.Fatalf("midnight UTC waiver still active: %+v %v", expired, err)
		}
	})
	t.Run("retest cannot overlap previous collection", func(t *testing.T) {
		plan := p
		plan.History = []int64{2}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		target, err := svc.Run(5)
		if err != nil {
			t.Fatal(err)
		}
		// The capture under review began on Jan 2 and was paused. Its
		// higher-ID retest started one second before collection ended.
		if _, err := db.Conn().Exec("UPDATE runs SET completed_at='2026-01-05 00:00:01' WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Build(target, raw); err == nil {
			t.Fatal("accepted a retest that started during the preceding run")
		}
		// A shared timestamp is valid at SQLite's one-second precision.
		if _, err := db.Conn().Exec("UPDATE runs SET completed_at='2026-01-05 00:00:00' WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Build(target, raw); err != nil {
			t.Fatalf("rejected chronological runs at the same second: %v", err)
		}
	})
}
