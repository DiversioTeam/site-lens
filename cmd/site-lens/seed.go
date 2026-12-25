package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// settleSeed decides where a crawl starts when its seed forwards to `final`.
// "example.com" and "www.example.com" are one site to everybody but a program,
// so the crawl moves along. Anything else can be somebody else's site: the
// person who typed the address decides, with the command at hand.
func settleSeed(seed, final string) (string, error) {
	from, err := url.Parse(seed)
	if err != nil {
		return seed, nil
	}
	to, err := url.Parse(final)
	if err != nil || strings.EqualFold(from.Hostname(), to.Hostname()) {
		return seed, nil // Another path, or HTTPS in place of HTTP. The crawl follows that itself.
	}
	bare := func(u *url.URL) string { return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") }
	if bare(from) != bare(to) || from.Port() != "" || to.Port() != "" {
		to.RawQuery, to.Fragment = "", ""
		return "", fmt.Errorf("%s forwards to another host, %s\nA crawl stays on one host. To crawl that one, run:\n  site-lens crawl run %s", from.Host, to.Host, normalize.Redact(to.String()))
	}
	moved := *from
	moved.Scheme, moved.Host = to.Scheme, to.Host
	return moved.String(), nil
}

// moveHost gives an address that was typed for the old host the new one.
func moveHost(raw, from, to string) string {
	u, err := url.Parse(raw)
	old, errOld := url.Parse(from)
	settled, errNew := url.Parse(to)
	if err != nil || errOld != nil || errNew != nil || !strings.EqualFold(u.Host, old.Host) {
		return raw
	}
	u.Scheme, u.Host = settled.Scheme, settled.Host
	return u.String()
}

// nothingSaved says why a crawl has no page, and what can be done about it. A
// report about nothing would look like a clean bill of health.
func nothingSaved(attempts []storage.URLAttempt) string {
	return noPagesReason(attempts, true)
}

func noPagesReason(attempts []storage.URLAttempt, includeServerText bool) string {
	if len(attempts) == 0 {
		return "No address was allowed by the filters, the depth or the inventory. Check those settings."
	}
	first := attempts[0]
	kind := seo.AttemptStatus(first.ErrorType)
	if kind == seo.AttemptRobotsUnavailable {
		// The first request asks for robots.txt, so it is the one that finds out that the site is not there.
		for _, cause := range []seo.AttemptStatus{seo.AttemptDNSError, seo.AttemptTimeout, seo.AttemptConnRefused, seo.AttemptConnError, seo.AttemptSSLError} {
			if strings.HasSuffix(first.ErrorMessage, "("+string(cause)+")") {
				kind = cause
			}
		}
	}
	switch kind {
	case seo.AttemptRobotsDenied:
		return "Its robots.txt asks crawlers like this one to stay away. If the site is yours, allow \"SiteLens\" there."
	case seo.AttemptRobotsUnavailable:
		return "Its robots.txt could not be read, so nobody can tell what may be crawled. Open /robots.txt in a browser to see what it answers, and try again later."
	case seo.AttemptOutOfScope:
		return "It leads to another host or into a private network. Open it in a browser, and crawl the address that you see there."
	case seo.AttemptBudgetExceeded:
		return "The limit on requests, bytes or time was used up before the first page. Raise it in the configuration."
	case seo.AttemptFilteredOut:
		return "The filters in the configuration leave this address out."
	case seo.AttemptDNSError:
		return "There is no site by that name. Check the spelling, and that this computer is online."
	case seo.AttemptTimeout:
		return "It did not answer in time. Try again later, or raise crawl.timeout in the configuration."
	case seo.AttemptConnRefused, seo.AttemptConnError:
		return "The connection failed. Check the address, and that the site is up."
	case seo.AttemptSSLError:
		return "Its certificate cannot be trusted, so the connection was closed. A browser would warn as well."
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
		return "It forwards to another page, and crawl.follow_redirects is off in the configuration."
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
	case first.ContentType != "" && !strings.Contains(strings.ToLower(first.ContentType), "html"):
		if !includeServerText {
			return "The response was not HTML. Try a web page."
		}
		return fmt.Sprintf("It sent %q and no HTML page.", first.ContentType)
	}
	if !includeServerText {
		return "Check the saved requests with query --status all."
	}
	return "The reason is not known. " + first.ErrorMessage
}
