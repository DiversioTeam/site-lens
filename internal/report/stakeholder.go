package report

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type explanation struct{ Problem, Impact string }

// Each entry describes what was actually observed and who may be affected.
// Keep the repair request in the same vocabulary as the command line.
var explanations = map[string]explanation{
	"multiple_titles":                   {"The page has more than one title.", "Browsers show the first one, which may be old or empty."},
	"meta_refresh_loop":                 {"The page forwards in a circle.", "Visitors never reach a page."},
	"meta_refresh_redirect":             {"The page forwards with an old method.", "Visitors wait and search engines may keep the wrong address."},
	"search_crawler_blocked":            {"The site blocks a search crawler.", "People may miss these pages in search results."},
	"previews":                          {"Link previews are incomplete.", "People who receive a link may see a preview that leaves out key details."},
	"canonical_cycle":                   {"Preferred addresses point in a circle.", "Search engines cannot tell which page to show."},
	"canonical_target_chain":            {"The preferred address names another page.", "Search engines may choose the wrong page."},
	"canonical_target_redirect":         {"The preferred address redirects elsewhere.", "Search engines may choose the wrong page."},
	"canonical_target_return":           {"The preferred address redirects back to this page.", "Search engines may choose the wrong page."},
	"canonical_target_broken":           {"The preferred address did not work.", "People coming from search may hit a dead end."},
	"invalid_hreflang":                  {"A link gives the wrong language information.", "Visitors may land on a page they cannot read."},
	"unnamed_button":                    {"A button has no name.", "People using a screen reader may hear only “button”."},
	"placeholder_only_field":            {"A field has only a hint.", "The hint disappears when somebody types."},
	"unlabelled_form_field":             {"A form field has no readable label.", "A screen reader may not say what to enter."},
	"broken_urls":                       {"Some addresses did not work.", "Visitors may be unable to finish a task."},
	"broken_key_urls":                   {"An important address did not work.", "Visitors may be unable to enter the site or reach a key page."},
	"missing_title":                     {"The page has no title.", "Readers may struggle to find it among open tabs."},
	"title_too_short":                   {"The title is very short.", "People searching may need more detail to choose a result."},
	"title_too_long":                    {"The title is long.", "The title may be cut in search results."},
	"template_variable_leak":            {"The page has unfinished template text.", "Readers may see instructions meant for the site editor."},
	"stale_year_in_title":               {"The title mentions a past year.", "Readers may wonder whether the advice still applies."},
	"missing_meta_description":          {"There is no short description for search results.", "People searching may see a less helpful excerpt."},
	"meta_description_too_short":        {"The description is very short.", "People searching may miss what makes this page useful."},
	"meta_description_too_long":         {"The description is long.", "The description may be cut in search results."},
	"missing_h1":                        {"There is no readable main heading.", "Readers who scan headings may miss the topic."},
	"multiple_h1":                       {"The code has several main headings.", "Readers may struggle to find the start of the page. Styles can hide extra headings, so look at the page first."},
	"html_lang_missing":                 {"The page does not say which language it uses.", "A screen reader may pronounce words incorrectly."},
	"viewport_missing":                  {"The page does not tell phones how to fit it on screen.", "Phone users may need to zoom in to read."},
	"charset_missing":                   {"The page leaves the text format unclear.", "Readers may see symbols in place of letters."},
	"og_title_missing":                  {"Shared links have no suggested title.", "People receiving the link may see an unclear preview."},
	"og_description_missing":            {"Shared links have no suggested description.", "People receiving the link may not know what to expect."},
	"og_image_missing":                  {"Shared links have no suggested picture.", "People receiving the link may see an unrelated picture."},
	"twitter_card_missing":              {"Some apps lack instructions for a link preview.", "Readers may see just the address."},
	"broken_internal_link":              {"A link leads to a page that did not open.", "Visitors following it may get stuck."},
	"internal_link_to_redirect":         {"A link goes through another address first.", "Visitors may wait longer for the page."},
	"internal_link_to_noncanonical_url": {"A link uses a different address from the preferred one.", "Visitors may bookmark a copy of the page."},
	"missing_image_alt":                 {"An image lacks a text description.", "People who cannot see it may miss important information."},
	"noindex_robots_meta":               {"The page asks to stay out of search.", "People searching may miss it. This may be intentional."},
	"x_robots_noindex":                  {"The site asks search engines to leave this page out.", "People searching may miss it. This may be intentional."},
	"nosnippet":                         {"The site limits previews in search results.", "People searching may see less detail. This may be intentional."},
	"canonical_missing":                 {"The page does not say which address search engines should use.", "This matters only when the same page opens at more than one address."},
	"canonical_invalid":                 {"The preferred address is unclear or invalid.", "Search engines may pick the wrong page."},
	"canonical_conflict":                {"The page gives several preferred addresses.", "Search engines may show the wrong version."},
	"canonical_points_to_different_url": {"The page names another address as the preferred one.", "People searching may see that page instead."},
	"canonical_host_differs":            {"The preferred page uses a different site address.", "People searching may land on another site."},
	"thin_content":                      {"The page has little text.", "A short page may be enough."},
	"script_only_content":               {"The page shows no content without scripts.", "Some search engines and assistants may see an empty page. This review saw no content either."},
	"page_alias":                        {"The same page has several addresses.", "Search engines may choose the wrong address."},
	"duplicate_title":                   {"Several pages share a title.", "Readers may confuse them in search results."},
	"duplicate_meta_description":        {"Several pages share a description.", "People searching may struggle to choose the right page."},
	"duplicate_content_normalized":      {"Several pages have the same wording.", "Readers may be unsure which copy to trust."},
	"structured_data_missing":           {"The page does not label key details for search engines.", "Search engines may miss some details about the page."},
	"jsonld_invalid":                    {"Some details for search engines are unreadable.", "People searching may miss useful details about the page."},
	"raw_markup_pollution":              {"Code appears in the page text.", "Readers may see unfinished content."},
	"answer_readiness_weak":             {"A long page has no subheadings or extra details for search services.", "Readers may struggle to find a specific answer."},
	"main_landmark_missing":             {"The main content is not marked for screen readers.", "Screen reader users may have to listen to every menu first."},
	"multiple_main_landmarks":           {"The page marks several areas as the main one.", "Screen reader users may jump to the wrong section."},
	"heading_level_skip":                {"The order of headings skips a level.", "Readers who navigate by heading may lose their place."},
	"unlabelled_link_element":           {"A link has no readable name.", "Screen reader users may not know where it goes."},
	"empty_anchor_text":                 {"A link has no visible wording.", "Visitors may not know where the link goes."},
	"ai_search_crawler_blocked":         {"The site blocks a search service.", "People using that service may not find the page."},
	"ai_training_crawler_blocked":       {"The site blocks a service that collects training material.", "This limits reuse of the publisher’s work. It may be intentional."},
	"llms_txt_missing":                  {"The site has no optional guide for automated readers.", "Some services can use a guide to find key pages. It is optional."},
}

// PlainFinding is one row of the stakeholder report.
type PlainFinding struct {
	explanation
	Priority, Scope, Request string
	Examples                 []string
	Harm, Affected           int
	Element, Term            string
	NeverRare                bool // about the whole site or a key page
}

// harm puts barriers to completing a task first among findings of equal weight.
func harm(code string) int {
	switch code {
	case "noindex_robots_meta", "x_robots_noindex":
		return 2
	case "viewport_missing", "script_only_content", "search_crawler_blocked", "broken_key_urls", "broken_urls", "broken_internal_link", "unlabelled_form_field", "unnamed_button", "unlabelled_link_element", "missing_image_alt":
		return 1
	}
	return 0
}

func plainFindings(data ReportData) []PlainFinding {
	var rows []PlainFinding
	add := func(code, priority, scope string, examples []string, count int, neverRare bool) {
		text, ok := explanations[code]
		if !ok {
			text = explanation{"An earlier check found a problem.", "Ask the site team who may be affected."}
		}
		action := actions[code]
		if action == "" {
			action = "Review the saved finding with the site team"
		}
		rows = append(rows, PlainFinding{text, priority, scope, action, examples[:min(len(examples), 3)], harm(code), count, "", terms[code], neverRare})
	}
	for _, f := range data.PriorityFixes {
		if f.Code == "broken_urls" || f.Code == "broken_key_urls" {
			add(f.Code, f.Priority, fmt.Sprintf("%d of %d addresses checked", f.Affected, data.Coverage.ObservedURLs), f.SampleURLs, f.Affected, f.Code == "broken_key_urls")
		}
	}
	var previewURLs []string
	missing := map[string]bool{}
	previewPriority := ""
	previewEligible, previewLabel := 0, ""
	for _, g := range data.IssueGroups {
		if g.closed() || g.Code == "twitter_card_missing" || g.Code == "llms_txt_missing" { // Optional files.
			continue
		}
		if g.Code == "internal_link_to_noncanonical_url" && ruleNumber(data.Provenance.RuleVersion) < 26 {
			continue
		}
		scope := fmt.Sprintf("%d of %d pages", g.Count, g.EligibleCount)
		if g.Scope == "site" {
			scope = "Site policy"
			if g.Code == "search_crawler_blocked" && len(g.Examples) > 0 {
				scope = g.Examples[0].Details
			}
			if _, list, ok := strings.Cut(g.firstDetails(), " blocked="); ok && g.Code == "ai_search_crawler_blocked" {
				var names []string
				for s := range strings.SplitSeq(list, ", ") {
					name, _, _ := strings.Cut(s, " ")
					names = append(names, name)
				}
				scope = "In robots.txt: " + strings.Join(names, ", ")
			}
		} else if g.EligibleCount == 1 {
			scope = "1 of 1 page"
		}
		if g.Scope != "site" && g.EligibleCount != data.Coverage.SavedHTMLPages {
			scope = g.pageScope(scope)
		}
		var examples []string
		for _, ex := range g.Examples {
			if ex.URL != "" && !ex.SamePage {
				examples = append(examples, ex.URL)
			}
		}
		priority := "P2"
		switch g.Severity {
		case "error":
			priority = "P0"
		case "warning":
			priority = "P1"
		}
		if (g.Code == "noindex_robots_meta" || g.Code == "x_robots_noindex") && (data.Coverage.StartExcluded || data.Coverage.mostlyClosed) {
			priority = "P0"
		}
		if previewRule(g.Code) {
			missing[g.Code] = true
			if previewPriority == "" || priority < previewPriority {
				previewPriority = priority
			}
			previewEligible = max(previewEligible, g.EligibleCount)
			previewLabel = g.PageLabel
			for _, raw := range examples {
				if !slices.Contains(previewURLs, raw) {
					previewURLs = append(previewURLs, raw)
				}
			}
			continue
		}
		// Some of these pages have a fault of their own.
		if g.TemplatePages > 0 && (g.InfoPages == 0 || priority != "P1") {
			on := fmt.Sprintf("%d of these %d pages", g.TemplatePages, g.Count)
			if g.TemplatePages == g.Count {
				on = "all of them"
			}
			if g.templateOnly {
				scope += ". The same element on " + on + ". One change may fix them all."
			} else {
				scope += ". One element repeats on " + on + ". Start with it, then check for others."
			}
		}
		affected := g.Count
		if g.InfoPages > 0 && priority != "P2" {
			affected -= g.InfoPages
			examples = examples[:min(len(examples), affected)]
			scope = strings.TrimSuffix(scope, ".") + fmt.Sprintf(". Fix %d of these pages and review the other %d.", affected, g.InfoPages)
		}
		add(g.Code, priority, scope, examples, affected, g.Scope == "site")
		row := &rows[len(rows)-1]
		for _, ex := range g.Examples {
			if len(ex.Elements) > 0 && slices.Contains(row.Examples, ex.URL) {
				element := g.commonElement(ex.Elements, examples)
				// Skips store the previous heading followed by the one that jumps.
				if g.Code == "heading_level_skip" && len(ex.Elements) > 1 {
					element = ex.Elements[1]
				}
				// Show the element that the scope talks about.
				if strings.Contains(scope, ". Start with it") || strings.Contains(scope, ". One change") {
					if i := slices.IndexFunc(ex.Elements, func(s string) bool { return extract.SameElement(s, g.TemplateElement) }); i >= 0 {
						element = ex.Elements[i]
					} else {
						element = g.templateExample()
					}
				}
				if before, ok := strings.CutSuffix(element, extract.LooseLabel); ok {
					element = before
					row.Impact += " On the example page, a label is beside the field, but the code does not connect them."
				}
				// Say the cause in words. The shortened example can lose it.
				if before, _, ok := strings.Cut(element, ". An earlier element has the same ID"); ok {
					element = before
					row.Impact += " On the example page, an earlier element has the same ID, so a label for that ID does not reach the field."
					row.Request, row.Term = "Give each field its own ID and its own label", "id, label"
				}
				r := []rune(element)
				if len(r) > 120 {
					// Generated class names say little and push out the rest.
					r = []rune(classAttr.ReplaceAllString(element, ""))
				}
				if len(r) > 120 {
					r = append(r[:119], '…')
				}
				row.Element = string(r)
				break
			}
		}
		if g.Code == "thin_content" && priority == "P1" {
			row.Impact = "Visitors may find an empty page."
			if g.InfoPages > 0 {
				row.Impact += " On the pages for review, a short text may be enough."
			}
		}
		if g.hidden && g.InfoPages > 0 {
			where := " On the pages for review, the page’s own styles hide it at first"
			if priority == "P2" {
				where = " The page’s own styles hide it at first"
			}
			if g.Code == "unlabelled_link_element" {
				where += ", or another link names the same destination"
			}
			row.Impact += where + "."
			row.Request += ". Check whether visitors can open the hidden part"
		} else if g.Code == "unlabelled_link_element" && g.InfoPages > 0 {
			if priority == "P2" {
				row.Impact += " Another link on the page names the same destination."
			} else {
				row.Impact += " On the pages for review, another link names each destination."
			}
		}
		if g.Code == "unnamed_button" && strings.HasPrefix(row.Element, "<input") {
			row.Term = "value"
		}
		if tag := strings.ToLower(row.Element); strings.HasPrefix(tag, "<input") && (strings.Contains(tag, `type="checkbox"`) || strings.Contains(tag, `type="radio"`)) {
			row.Impact = strings.Replace(row.Impact, explanations[g.Code].Impact, "Screen reader users may not know what it switches.", 1)
		}
		g.describeExamples(row, examples)
	}
	if previewPriority != "" {
		n := data.Coverage.IncompletePreviews
		scope := "Shared links"
		if n > 0 {
			previewEligible = max(previewEligible, n)
			scope = fmt.Sprintf("%d of %d pages", n, previewEligible)
			if previewEligible == 1 {
				scope = "1 of 1 page"
			}
		}
		if previewLabel != "" {
			scope = IssueGroupSummary{Count: n, EligibleCount: previewEligible, PageLabel: previewLabel}.pageScope("")
		}
		add("previews", previewPriority, scope, previewURLs, n, false)
		var parts, tags []string
		for _, name := range []string{"title", "description", "image"} {
			if missing["og_"+name+"_missing"] {
				tags = append(tags, "og:"+name)
				if name == "image" {
					name = "picture"
				}
				parts = append(parts, name)
			}
		}
		request := parts[0]
		if len(parts) > 1 {
			request = strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
		}
		rows[len(rows)-1].Request = "Add a " + request + " for shared links"
		rows[len(rows)-1].Term = strings.Join(tags, ", ")
	}
	data.Coverage = data.Coverage.forScore()
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		// Use a band to keep the ordering transitive. Search exclusions can
		// make a whole page unreachable even on a large site.
		rareA := !a.NeverRare && a.Harm < 2 && a.Affected*5 < data.Coverage.SavedHTMLPages
		rareB := !b.NeverRare && b.Harm < 2 && b.Affected*5 < data.Coverage.SavedHTMLPages
		if rareA != rareB {
			return rareB
		}
		if a.Harm != b.Harm {
			return a.Harm > b.Harm
		}
		return a.Affected > b.Affected
	})
	return rows
}

// FindingCount counts the rows after grouping link previews and omitting technical hints.
func FindingCount(data ReportData) int { return len(plainFindings(data)) }

// FirstRequests returns the requests that head the stakeholder report so that the terminal never names another order.
func FirstRequests(data ReportData, n int) []PlainFinding {
	rows := plainFindings(data)
	return rows[:min(len(rows), n)]
}

// terms give a developer the exact name of what a plain request asks for.
var terms = map[string]string{
	"canonical_cycle":                   `link rel="canonical"`,
	"canonical_target_broken":           `link rel="canonical"`,
	"canonical_target_return":           `link rel="canonical"`,
	"canonical_target_redirect":         `link rel="canonical"`,
	"canonical_target_chain":            `link rel="canonical"`,
	"canonical_missing":                 `link rel="canonical"`,
	"canonical_invalid":                 `link rel="canonical"`,
	"canonical_conflict":                `link rel="canonical"`,
	"canonical_points_to_different_url": `link rel="canonical"`,
	"canonical_host_differs":            `link rel="canonical"`,
	"page_alias":                        `link rel="canonical"`,
	"invalid_hreflang":                  "hreflang",
	"missing_title":                     "title",
	"title_too_short":                   "title",
	"title_too_long":                    "title",
	"duplicate_title":                   "title",
	"missing_meta_description":          `meta name="description"`,
	"meta_description_too_short":        `meta name="description"`,
	"meta_description_too_long":         `meta name="description"`,
	"duplicate_meta_description":        `meta name="description"`,
	"missing_h1":                        "h1",
	"multiple_h1":                       "h1",
	"multiple_titles":                   "title",
	"heading_level_skip":                "h1 to h6",
	"html_lang_missing":                 "html lang",
	"viewport_missing":                  `meta name="viewport"`,
	"charset_missing":                   "meta charset",
	"missing_image_alt":                 "alt",
	"noindex_robots_meta":               "noindex",
	"x_robots_noindex":                  "X-Robots-Tag",
	"structured_data_missing":           "JSON-LD, schema.org",
	"jsonld_invalid":                    "JSON-LD",
	"main_landmark_missing":             "main",
	"multiple_main_landmarks":           "main",
	"unlabelled_form_field":             "label",
	"placeholder_only_field":            "label",
	"unnamed_button":                    "aria-label",
	"script_only_content":               "server-side rendering",
	"unlabelled_link_element":           "alt, aria-label",
	"llms_txt_missing":                  "llms.txt",
}

var actions = map[string]string{
	"multiple_titles":                   "Keep the best title and remove the others",
	"meta_refresh_loop":                 "Point the address at a page that opens",
	"meta_refresh_redirect":             "Redirect on the server with status 301 or 308",
	"search_crawler_blocked":            "Allow search crawlers to read public pages in robots.txt",
	"ai_search_crawler_blocked":         "Confirm which search services should have access",
	"ai_training_crawler_blocked":       "Confirm the policy for training on this material",
	"llms_txt_missing":                  "Decide whether a guide would help people find key pages",
	"canonical_cycle":                   "Choose one preferred address for these pages",
	"canonical_target_broken":           "Correct the preferred page address",
	"canonical_target_return":           "Correct the preferred page address",
	"canonical_target_redirect":         "Correct the preferred page address",
	"canonical_target_chain":            "Correct the preferred page address",
	"invalid_hreflang":                  "Check the language listed for each translation",
	"unnamed_button":                    "Give each button a name",
	"unlabelled_form_field":             "Give each form field a readable label",
	"placeholder_only_field":            "Connect a visible label that stays beside the field",
	"broken_urls":                       "Correct the links to these addresses, or restore the pages",
	"broken_key_urls":                   "Restore key pages that could not be reached",
	"missing_title":                     "Add a page title",
	"title_too_short":                   "Make the short title more specific",
	"title_too_long":                    "Shorten the page title",
	"template_variable_leak":            "Replace unfinished template text",
	"stale_year_in_title":               "Check the year in the title",
	"missing_meta_description":          "Add a short page description for search results",
	"meta_description_too_short":        "Make the page description more specific",
	"meta_description_too_long":         "Shorten the page description",
	"missing_h1":                        "Add a main heading",
	"multiple_h1":                       "Choose one main heading",
	"html_lang_missing":                 "Set the page language",
	"viewport_missing":                  "Set the page width for phones",
	"charset_missing":                   "Specify how to read text characters",
	"og_title_missing":                  "Add a title for shared links",
	"og_description_missing":            "Add a description for shared links",
	"og_image_missing":                  "Add an image for shared links",
	"twitter_card_missing":              "Set how shared links should look",
	"broken_internal_link":              "Fix links to broken pages",
	"internal_link_to_redirect":         "Link directly to the final page. Keep a stop that is meant, such as a sign-in",
	"internal_link_to_noncanonical_url": "Link to the preferred address if it shows the same content",
	"missing_image_alt":                 "Add text descriptions for images",
	"noindex_robots_meta":               "Check whether this page should stay out of search",
	"x_robots_noindex":                  "Check why the server hides this page from search",
	"nosnippet":                         "Check whether search results should hide previews",
	"canonical_missing":                 "Check whether the page needs a preferred address",
	"canonical_invalid":                 "Correct the preferred page address",
	"canonical_conflict":                "Choose one preferred page address",
	"canonical_points_to_different_url": "Check why another page is preferred",
	"canonical_host_differs":            "Check why another site is preferred",
	"thin_content":                      "Check that it answers what visitors come for",
	"script_only_content":               "Send the main text with the page itself, before scripts run",
	"duplicate_title":                   "Give each page a distinct title",
	"page_alias":                        "Redirect the extra address or set a preferred address",
	"duplicate_meta_description":        "Give each page a distinct description",
	"duplicate_content_normalized":      "Check for repeated page content",
	"structured_data_missing":           "Label important details in the page code where useful",
	"jsonld_invalid":                    "Fix the page details supplied to search engines",
	"raw_markup_pollution":              "Remove stray code from the page text",
	"answer_readiness_weak":             "Make the main answer easier to find",
	"main_landmark_missing":             "Mark the main content",
	"multiple_main_landmarks":           "Mark just one main content area",
	"heading_level_skip":                "Put headings in order without skipping levels",
	"unlabelled_link_element":           "Give unnamed links a name and remove empty ones",
	"empty_anchor_text":                 "Check links with no text",
}

func previewRule(code string) bool {
	switch code {
	case "og_title_missing", "og_description_missing", "og_image_missing":
		return true
	}
	return false
}

// changeLines lists each change once and says how many pages it is about.
func changeLines(d RunDiff) (lines []string) {
	for _, u := range d.FixedBrokenURLs {
		lines = append(lines, "Works again — "+u)
	}
	for _, u := range d.NewlyBrokenURLs {
		lines = append(lines, "No longer opens — "+u)
	}
	for _, u := range d.NowClosedURLs {
		lines = append(lines, "Now asks for a sign-in or refuses us, open it in a private window — "+u)
	}
	pages := map[string]map[string]bool{}
	var order []string
	open := map[string]bool{}
	for _, f := range d.FindingChanges {
		if f.Change == "still_failing" || f.Change == "introduced" || f.Change == "first_seen" || f.Change == "unobserved" {
			open[f.Code+" "+f.URL] = true
		}
	}
	for _, f := range d.FindingChanges {
		text := changeText(f)
		if strings.HasPrefix(text, "Resolved") && (open[f.Code+" "+f.URL] || d.open[f.Code+" "+f.URL]) {
			continue // Another part of the page has the problem, or nobody knows.
		}
		if text == "" {
			continue
		}
		if pages[text] == nil {
			pages[text] = map[string]bool{}
			order = append(order, text)
		}
		pages[text][f.URL] = true
	}
	for _, text := range order {
		if n := len(pages[text]); n > 1 {
			text += fmt.Sprintf(" (%d pages)", n)
		} else {
			for page := range pages[text] {
				if name := addressName(page); name != "" {
					text += " (" + name + ")"
				}
			}
		}
		lines = append(lines, text)
	}
	return lines
}

func changeText(f FindingChange) string {
	if f.Code == "twitter_card_missing" {
		return ""
	}
	problem := explanations[f.Code].Problem
	if problem == "" {
		return ""
	}
	switch f.Change {
	case "introduced":
		return "New — " + problem
	case "first_seen":
		return "Seen for the first time — " + problem
	case "fixed":
		switch f.Code {
		case "missing_title":
			return "The page now has a title."
		case "missing_meta_description":
			return "The page now has a short description for search results."
		case "canonical_missing":
			return "The page now tells search engines which address to use."
		case "broken_internal_link":
			return "A link that failed before now works."
		}
		return "Resolved since the last review — “" + problem + "”"
	}
	return ""
}

// startAddress prefers the page where the review began. A site can hold
// several reviews that started at different pages.
func startAddress(d ReportData) string {
	for _, s := range []string{d.Run.StartURL, d.Site.BaseURL} {
		// A server on the author's own computer is gone for everyone else.
		if u, err := url.Parse(s); err == nil && webAddress(s) && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback() {
			return s
		}
	}
	return ""
}

func addressName(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	path := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(u.Path)
	if u.RawPath != "" {
		path = u.RawPath // An encoded slash makes it another page.
	}
	name := u.Host + path
	if u.Path == "/" {
		name = u.Host
	}
	if u.RawQuery != "" {
		name = u.Host + path + "?" + u.RawQuery // another page than the one without it
	}
	return name
}

func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https")
}

var classAttr = regexp.MustCompile(` class="[^"]*"`)

type crawlerGroup struct {
	Name, State string
	Members     []seo.AICrawlerPolicy
}

func groupCrawlers(policies []seo.AICrawlerPolicy) []crawlerGroup {
	groups := []crawlerGroup{{Name: "Assistants that answer questions"}, {Name: "Collectors of training text"}, {Name: "Web search services (Google, Bing)"}}
	for _, p := range policies {
		i := 0
		if p.Role == seo.CrawlerRoleWeb {
			i = 2
		} else if p.Role == seo.AICrawlerRoleTraining {
			i = 1
		}
		g := &groups[i]
		state := p.AccessSummary()
		if len(g.Members) == 0 {
			g.State = state
		} else if g.State != state {
			g.State = ""
		}
		g.Members = append(g.Members, p)
	}
	return slices.DeleteFunc(groups, func(g crawlerGroup) bool { return len(g.Members) == 0 })
}

func uncountedWords(c CoverageSummary) string {
	if c.UncountedPages == 0 {
		return "not counted"
	}
	return fmt.Sprintf("not counted for %d of %d pages", c.UncountedPages, c.forScore().SavedHTMLPages)
}

func eligiblePages(code string) string {
	switch code {
	case "unlabelled_form_field", "placeholder_only_field":
		return " with forms"
	case "unnamed_button":
		return " with buttons"
	case "missing_image_alt":
		return " with images"
	case "title_too_long", "title_too_short", "duplicate_title", "stale_year_in_title":
		return " with titles"
	case "meta_description_too_long", "meta_description_too_short", "duplicate_meta_description":
		return " with descriptions"
	case "broken_internal_link", "internal_link_to_redirect", "internal_link_to_noncanonical_url", "empty_anchor_text":
		return " with checked internal links"
	case "multiple_h1":
		return " with a main heading"
	case "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", "canonical_target_broken":
		return " naming another preferred address"
	case "canonical_conflict", "canonical_invalid", "canonical_cycle", "canonical_host_differs", "canonical_points_to_different_url":
		return " with preferred addresses"
	case "invalid_hreflang":
		return " with language links"
	case "page_alias", "duplicate_content_normalized":
		return " with comparable text"
	case "jsonld_invalid":
		return " with structured data"
	case "heading_level_skip":
		return " checked for heading order"
	case "unlabelled_link_element":
		return " checked for link names"
	case "main_landmark_missing", "multiple_main_landmarks":
		return " checked for main areas"
	case "x_robots_noindex":
		return " with response instructions"
	case "answer_readiness_weak":
		return " with longer text open to search"
	case "thin_content":
		return " with a word count"
	}
	if !extract.SearchOnly(code) {
		return " that we could check"
	}
	return " open to search"
}

// oldAddressNote names old http:// addresses, which cost visitors a detour.
func oldAddressNote(r RunSummary) string {
	addresses := func(n int) string {
		if n == 1 {
			return "1 address"
		}
		return fmt.Sprintf("%d addresses", n)
	}
	var where string
	switch {
	case r.OldLinks > 0 && r.OldSitemapEntries > 0:
		where = fmt.Sprintf("Links still use http:// for %s of this site, and the sitemap for %s.", addresses(r.OldLinks), addresses(r.OldSitemapEntries))
	case r.OldLinks > 0:
		where = fmt.Sprintf("Links still use http:// for %s of this site.", addresses(r.OldLinks))
	case r.OldSitemapEntries > 0:
		where = fmt.Sprintf("The sitemap still uses http:// for %s of this site.", addresses(r.OldSitemapEntries))
	default:
		return ""
	}
	return where + " Our crawl uses the https:// form. Change them to https:// to save visitors a detour."
}

// firstURLs returns a few addresses to show in a report.
func firstURLs(list []BrokenURLEntry, n int) []string {
	var out []string
	for _, entry := range list[:min(n, len(list))] {
		out = append(out, entry.URL)
	}
	return out
}

// closedPages lists pages that ask to stay out of search. A few are normal, but
// only the owner can tell a basket from a page that customers look for.
func closedPages(d ReportData) []string {
	var out []string
	total := 0 // A page belongs to one of the two groups. Examples are capped.
	for _, g := range d.IssueGroups {
		if g.closed() {
			total += g.Count
			for _, ex := range g.Examples {
				if !ex.SamePage && !slices.Contains(out, ex.URL) {
					out = append(out, ex.URL)
				}
			}
		}
	}
	total = max(total, len(out))
	out = out[:min(len(out), 5)]
	if n := total - len(out); n > 0 && len(out) > 0 {
		out = append(out, fmt.Sprintf("and %d more", n))
	}
	return out
}

// outsideStart tells the reader when the sample went beyond the section that
// the review was asked for.
func outsideStart(d ReportData) string {
	n := d.Coverage.OutsideSeedPath
	if n == nil || *n == 0 {
		return ""
	}
	u, err := url.Parse(d.Run.StartURL)
	if err != nil || strings.Trim(u.Path, "/") == "" {
		return ""
	}
	if *n == 1 {
		return "The review also read 1 address outside " + u.Path + "."
	}
	return fmt.Sprintf("The review also read %d addresses outside %s.", *n, u.Path)
}
