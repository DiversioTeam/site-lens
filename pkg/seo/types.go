// Package seo defines shared domain types for Site Lens.
package seo

import "time"

// RunState represents the explicit lifecycle states of a crawl run.
type RunState string

const (
	RunQueued    RunState = "queued"
	RunRunning   RunState = "running"
	RunPaused    RunState = "paused"
	RunStopping  RunState = "stopping"
	RunStopped   RunState = "stopped"
	RunFailed    RunState = "failed"
	RunCompleted RunState = "completed"
)

// AttemptStatus classifies the outcome of a single URL fetch attempt.
// This is the canonical type used throughout the system. The storage
// layer maps these to the error_type column in url_attempts and
// attempt_status in saved_pages.
type AttemptStatus string

const (
	AttemptSuccess      AttemptStatus = "success"
	AttemptRedirect     AttemptStatus = "redirect"
	AttemptClientError  AttemptStatus = "client_error"
	AttemptServerError  AttemptStatus = "server_error"
	AttemptDNSError     AttemptStatus = "dns_error"
	AttemptTimeout      AttemptStatus = "timeout"
	AttemptConnRefused  AttemptStatus = "conn_refused"
	AttemptSSLError     AttemptStatus = "ssl_error"
	AttemptConnError    AttemptStatus = "connection_error"
	AttemptFileTooLarge AttemptStatus = "file_too_large"
	AttemptRobotsDenied AttemptStatus = "robots_denied"
	AttemptFilteredOut  AttemptStatus = "filtered_out"
)

// IsNetworkError returns true if the status represents a network-level
// failure (DNS, timeout, connection, SSL) rather than an HTTP response.
func (s AttemptStatus) IsNetworkError() bool {
	switch s {
	case AttemptDNSError, AttemptTimeout, AttemptConnRefused,
		AttemptSSLError, AttemptConnError, AttemptFileTooLarge:
		return true
	}
	return false
}

// IsHTTPError returns true if the status represents an HTTP-level
// client or server error (4xx, 5xx).
func (s AttemptStatus) IsHTTPError() bool {
	return s == AttemptClientError || s == AttemptServerError
}

// LinkPlacement describes where on a source page a link was found.
type LinkPlacement string

const (
	LinkNav    LinkPlacement = "navigation"
	LinkFooter LinkPlacement = "footer"
	LinkBody   LinkPlacement = "body"
	LinkImage  LinkPlacement = "image"
)

// IssueSeverity defines the severity level of a detected issue.
type IssueSeverity string

const (
	IssueError   IssueSeverity = "error"
	IssueWarning IssueSeverity = "warning"
	IssueInfo    IssueSeverity = "info"
)

// AIJobState represents the lifecycle of an AI analysis job.
type AIJobState string

const (
	AIJobQueued    AIJobState = "queued"
	AIJobRunning   AIJobState = "running"
	AIJobCompleted AIJobState = "completed"
	AIJobFailed    AIJobState = "failed"
	AIJobCancelled AIJobState = "cancelled"
)

// RunMetrics holds the explicit crawl run counters.
type RunMetrics struct {
	Discovered     int
	Scheduled      int
	Attempted      int
	SavedPages     int
	FailedAttempts int
	DepthReached   int
	StartTime      time.Time
	EndTime        *time.Time
	Speed          float64 // pages per minute
}

// RuntimeConfig holds per-run crawl configuration.
type RuntimeConfig struct {
	MaxDepth        int      `json:"max_depth"`
	MaxURLs         int      `json:"max_urls"`
	Delay           float64  `json:"delay"`
	FollowRedirects bool     `json:"follow_redirects"`
	CrawlExternal   bool     `json:"crawl_external"`
	UserAgent       string   `json:"user_agent"`
	AcceptLanguage  string   `json:"accept_language"`
	Timeout         int      `json:"timeout"`
	Retries         int      `json:"retries"`
	RespectRobots   bool     `json:"respect_robots"`
	Concurrency     int      `json:"concurrency"`
	SitemapURLs     []string `json:"sitemap_urls,omitempty"`
}
