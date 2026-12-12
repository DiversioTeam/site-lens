package seo

// AnswerRecording ties untrusted answer text to a frozen panel and a saved
// crawl. The recording is evidence supplied by an operator or a simulation.
type AnswerRecording struct {
	Version     int           `json:"version"`
	RunID       int64         `json:"run_id"`
	PanelSHA256 string        `json:"panel_sha256"`
	Worker      *AnswerWorker `json:"worker,omitempty"`
	Trials      []AnswerTrial `json:"trials"`
}

// AnswerWorker identifies separate simulation artifacts without retaining
// raw prompts, executable code, credentials or provider logs.
type AnswerWorker struct {
	Version      string `json:"version"`
	PromptSHA256 string `json:"prompt_sha256"`
	LogSHA256    string `json:"log_sha256"`
}

type AnswerTrial struct {
	ID            string              `json:"id"`
	Query         string              `json:"query"`
	Locale        string              `json:"locale"`
	Intent        string              `json:"intent"`
	Kind          string              `json:"kind"`
	Source        string              `json:"source"`
	Provider      string              `json:"provider"`
	Surface       string              `json:"surface"`
	Model         string              `json:"model"`
	Mode          string              `json:"mode"`
	RecordedAt    string              `json:"recorded_at"`
	Repeat        int                 `json:"repeat"`
	CostUSDMicros *int64              `json:"cost_usd_micros,omitempty"`
	Status        string              `json:"status"`
	Failure       string              `json:"failure,omitempty"`
	Answer        string              `json:"answer,omitempty"`
	Mention       string              `json:"mention,omitempty"`
	Citations     []AnswerCitation    `json:"citations,omitempty"`
	Adjudication  *AnswerAdjudication `json:"adjudication,omitempty"`
}

// Citation order is the supplied source order. The claim must be a verbatim
// span of the answer. The purported source span remains subject to verification.
type AnswerCitation struct {
	URL   string `json:"url"`
	Claim string `json:"claim"`
	Span  string `json:"span"`
}

type AnswerAdjudication struct {
	Reviewer    string `json:"reviewer"`
	ReviewedAt  string `json:"reviewed_at"`
	Correctness string `json:"correctness"`
	Support     string `json:"support"`
	Reason      string `json:"reason"`
}
