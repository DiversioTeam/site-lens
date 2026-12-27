package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func sameOrigin(a, b string) bool {
	_, x, e := ensureHTTPURL(a)
	_, y, f := ensureHTTPURL(b)
	return e == nil && f == nil && x.Scheme == y.Scheme && x.Host == y.Host
}

func settleSeed(seed, final, command string) (string, error) {
	_, from, err := ensureHTTPURL(seed)
	if err != nil {
		return "", err
	}
	_, to, err := ensureHTTPURL(final)
	if err != nil {
		return "", err
	}
	if from.Host == to.Host && from.Scheme == to.Scheme {
		return seed, nil
	}
	to.Fragment = ""
	if crawl.SeedPartner(from, to) {
		return to.String(), nil
	}
	to.RawQuery = ""
	return "", fmt.Errorf("%s forwards to another host, port or scheme (%s). To check it, run\n  %s %s", from.Host, to.Host, command, normalize.RedactURL(to.String()))
}

const budgetAdvice = "The limit on requests, bytes or time was used up before the first page. Raise it in the configuration."

const noSite = "There is no site by that name."

// nothingSaved says why a crawl has no page, and what can be done about it. A
// report about nothing would look like a clean bill of health.
func nothingSaved(attempts []storage.URLAttempt) string {
	return noPagesReason(attempts, true, "")
}

func noPagesReason(attempts []storage.URLAttempt, includeServerText bool, reason string) string {
	if reason == "rate_limited" || len(attempts) > 0 && attempts[0].ErrorType == "rate_limited" {
		return "The site asked for a longer wait. Try again later with a longer --delay."
	}
	if len(attempts) == 0 && reason == "budget" {
		return budgetAdvice
	}
	if len(attempts) == 0 {
		return "No address was allowed by the filters, the depth or the inventory. Check those settings."
	}
	first := attempts[0]
	kind := seo.AttemptStatus(first.ErrorType)
	if kind == seo.AttemptRobotsUnavailable {
		// The first request asks for robots.txt, so it is the one that finds out that the site is not there.
		for _, cause := range []seo.AttemptStatus{seo.AttemptDNSError, seo.AttemptTimeout, seo.AttemptConnRefused, seo.AttemptConnError, seo.AttemptSSLError, seo.AttemptRedirectLimit} {
			if strings.HasSuffix(first.ErrorMessage, "("+string(cause)+")") {
				kind = cause
			}
		}
	}
	if kind == seo.AttemptRedirectLimit && seo.AttemptStatus(first.ErrorType) == seo.AttemptRobotsUnavailable {
		return "Its robots.txt forwards in circles, or too many times. Serve the file, or answer 404 if there are no rules."
	}
	switch kind {
	case seo.AttemptRobotsDenied:
		return "Its robots.txt asks crawlers like this one to stay away. If the site is yours, allow \"SiteLens\" there."
	case seo.AttemptRobotsUnavailable:
		return "Its robots.txt could not be read, so nobody can tell what may be crawled. Open /robots.txt in a browser to see what it answers, and try again later."
	case seo.AttemptOutOfScope:
		if strings.Contains(first.ErrorMessage, "Use localhost") {
			return "This name points to this computer. Use localhost or 127.0.0.1."
		}
		if strings.Contains(first.ErrorMessage, "private network") && len(first.Hops) < 2 {
			return "This address is on a private network. Site Lens reads public sites, and previews at localhost."
		}
		if strings.Contains(first.ErrorMessage, "robots.txt") {
			return "The robots.txt address is outside the allowed sites. Check where it redirects."
		}
		if n := len(first.Hops); n >= 2 {
			from, e1 := url.Parse(first.RawURL)
			to, e2 := url.Parse(first.Hops[n-2].ResolvedURL)
			if e1 == nil && e2 == nil && from.Hostname() != to.Hostname() && crawl.SeedPartner(from, to) {
				return "The site redirects to " + normalize.RedactURL(to.String()) + ". Start a new crawl at that address."
			}
		}
		return "It leads to a different host, port, scheme or a private network. Open it in a browser, and crawl the address that you see there."
	case seo.AttemptBudgetExceeded:
		return budgetAdvice
	case seo.AttemptFilteredOut:
		return "The filters in the configuration leave this address out."
	case seo.AttemptDNSError:
		if u, err := url.Parse(first.RawURL); err == nil && strings.Contains(u.Hostname(), ".") && !strings.HasPrefix(u.Hostname(), "www.") {
			return noSite + " Check the spelling, or try www." + u.Hostname() + "."
		}
		return noSite
	case seo.AttemptTimeout:
		return "It did not answer in time. Try again later, or raise crawl.timeout in the configuration."
	case seo.AttemptConnRefused, seo.AttemptConnError:
		// A server for tests often has no certificate, and https is the default.
		if u, err := url.Parse(first.RawURL); err == nil && u.Scheme == "https" && u.Port() != "" {
			return "The connection failed. Check that the site is up. If it has no certificate, try http://" + u.Host + "."
		}
		return "The connection failed. Check the address, and that the site is up."
	case seo.AttemptSSLError:
		return "Its certificate could not be verified, so the connection was closed. Check its date, its name and that the server sends the whole certificate chain. Some browsers can fill in a missing part."
	case seo.AttemptDecodingError:
		return "The compressed page could not be read. Send plain HTML or valid gzip."
	case seo.AttemptExtractionFailed:
		return "The HTML could not be read. Check the file type and how deeply the tags are nested."
	case seo.AttemptFileTooLarge:
		return "The page is larger than this program reads."
	case seo.AttemptRedirectLoop, seo.AttemptRedirectLimit:
		return "It forwards in circles, or too many times. Visitors see an error as well."
	case seo.AttemptInvalidRedirect:
		return "It forwards to something that is no web address."
	}
	status := 0
	if first.StatusCode != nil {
		status = *first.StatusCode
	}
	switch {
	case status >= 300 && status < 400:
		if n := len(first.Hops); n > 0 && first.Hops[n-1].Termination == "not_followed" {
			return "The page redirects and crawl.follow_redirects is off. Enable it to follow the redirect."
		}
		return "The redirect did not reach a page. Check the Location header and crawl.follow_redirects."
	case status == 204:
		return "It answered HTTP 204, which means that there is no content."
	case status == 401 || status == 403:
		return fmt.Sprintf("It refused with HTTP %d. Some sites turn every program away, or ask for a password.", status)
	case status == 429:
		return "It answered HTTP 429, too many requests. Try again later with a longer --delay."
	case status >= 500:
		return fmt.Sprintf("It answered HTTP %d, an error of the site. Try again later.", status)
	case status >= 400:
		return fmt.Sprintf("It answered HTTP %d. Check the address.", status)
	case status == 205 || status == 206:
		return fmt.Sprintf("HTTP %d did not provide a full page. Request a complete page.", status)
	case first.ContentType == "":
		return "No Content-Type was supplied. Check that the page is served as text/html."
	case !strings.EqualFold(first.ContentType, "text/html") && !strings.EqualFold(first.ContentType, "application/xhtml+xml"):
		if !includeServerText {
			return "The response was not HTML. Try a web page."
		}
		return fmt.Sprintf("It sent %q and no HTML page.", first.ContentType)
	}
	if !includeServerText {
		return "Check the saved requests with query --status all."
	}
	return "Check the response body and encoding. " + first.ErrorMessage
}

// Inventory paths have already been resolved against the proposed origin.
func checkSeedMove(old, next string, flags map[string]string, p seo.ProviderPolicyConfig, routes []seo.RouteIntent) error {
	if old == next {
		return nil
	}
	reason := ""
	if flags["render-plan"] != "" {
		reason = "the render plan"
	}
	for _, r := range routes {
		for _, u := range append([]string{r.URL, r.Preferred, r.MigrationTarget}, r.Aliases...) {
			if sameOrigin(u, old) {
				reason = "the inventory"
			}
		}
	}
	for _, u := range p.PriorityURLs {
		if sameOrigin(u, old) {
			reason = "the provider policy"
		}
	}
	for _, i := range p.Intents {
		if sameOrigin(i.Prefix, old) {
			reason = "the provider policy"
		}
	}
	for _, c := range p.Controls {
		if sameOrigin(c.Prefix, old) {
			reason = "the provider policy"
		}
	}
	if reason == "" {
		return nil
	}
	return fmt.Errorf("The site moved but %s uses the old address. Update the settings and run\n  %s crawl run %s", reason, programName(), normalize.RedactURL(next))
}
