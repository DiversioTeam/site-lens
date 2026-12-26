package main

import (
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
)

func TestPageActions(t *testing.T) {
	for _, rule := range extract.IssueRuleDefinitions() {
		switch rule.Code {
		case extract.IssueCodeLLMSTxtMissing, extract.IssueCodeAITrainingCrawlerBlocked, extract.IssueCodeAISearchCrawlerBlocked:
			continue
		}
		if auditActions[rule.Code] == "" {
			t.Error(rule.Code)
		}
	}
}
