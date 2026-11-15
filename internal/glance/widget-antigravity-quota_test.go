package glance

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestFormatResetTime(t *testing.T) {
	now := time.Now()
	testCases := []struct {
		target   time.Time
		contains string
	}{
		{now.Add(2*24*time.Hour + 3*time.Hour), "za 2d"},
		{now.Add(3*time.Hour + 25*time.Minute), "za 3h"},
		{now.Add(45 * time.Minute), "m"},
		{now.Add(-10 * time.Minute), "odnowiono"},
	}

	for _, tc := range testCases {
		res := formatResetTime(tc.target.Format(time.RFC3339))
		if res == "" || (tc.contains != "" && !strings.Contains(res, tc.contains)) {
			t.Errorf("formatResetTime(%v) = %s, expected to contain %s", tc.target, res, tc.contains)
		}
	}
}

func TestFormatResetDatePL(t *testing.T) {
	parsed, err := time.Parse(time.RFC3339, "2026-11-22T06:36:55Z")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	res := formatResetDatePL(parsed)
	if !strings.Contains(res, "22 lis") {
		t.Errorf("formatResetDatePL expected to contain '22 lis', got '%s'", res)
	}
}

func TestParseQuotaSummaryJSON(t *testing.T) {
	sampleJSON := `{
		"response": {
			"groups": [
				{
					"displayName": "Gemini Models",
					"description": "Models: Flash, Pro",
					"buckets": [
						{
							"bucketId": "gemini-5h",
							"displayName": "Five Hour Limit Remaining",
							"window": "5h",
							"remainingFraction": 0.854,
							"resetTime": "2026-11-12T05:00:00Z"
						}
					]
				}
			]
		}
	}`

	var summary quotaSummaryResponse
	err := json.Unmarshal([]byte(sampleJSON), &summary)
	if err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if len(summary.Response.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(summary.Response.Groups))
	}

	g := summary.Response.Groups[0]
	if g.DisplayName != "Gemini Models" {
		t.Errorf("expected 'Gemini Models', got '%s'", g.DisplayName)
	}

	if len(g.Buckets) != 1 {
		t.Fatalf("expected 1 bucket, got %d", len(g.Buckets))
	}

	b := g.Buckets[0]
	if b.RemainingFraction != 0.854 {
		t.Errorf("expected 0.854, got %f", b.RemainingFraction)
	}
}
