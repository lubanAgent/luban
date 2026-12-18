package web

import "testing"

func TestTrialTokenUsageTracksMissingCacheBreakdown(t *testing.T) {
	var usage trialTokenUsage
	usage.recordModel(`{"inputTokens":11,"outputTokens":2,"cachedInputTokens":0}`)
	usage.recordModel(`{"inputTokens":19,"outputTokens":4,"cachedInputTokens":7}`)
	usage.recordModel(`{"inputTokens":5,"outputTokens":3}`)
	usage.recordModel("")
	expected := trialTokenUsage{
		ModelCalls: 4,
		Input:      trialTokenCount{Tokens: 35, Reported: 3},
		Output:     trialTokenCount{Tokens: 9, Reported: 3},
		Cached:     trialTokenCount{Tokens: 7, Reported: 2},
	}
	if usage != expected {
		t.Fatalf("got %+v, want %+v", usage, expected)
	}
}
