package session

import (
	"math"
	"testing"
)

func TestAgyLimits(t *testing.T) {
	limits, err := agyLimits([]byte(`{"status":"SUCCESS","response":"text","command":{"name":"usage","data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.75,"reset_time":"2027-01-05T17:40:35Z"},
			{"id":"gemini-5h","window":"5h","remaining_fraction":1},
			{"id":"gemini-monthly","window":"monthly","remaining_fraction":0.1}]},
		{"name":"Others","buckets":[{"id":"3p-5h","window":"5h","remaining_fraction":0}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if w := limits.Primary; w == nil || *w.UsedPercent != 0 || w.Duration != 300 || w.Reset != 0 {
		t.Fatalf("5 hours: %+v", w)
	}
	if w := limits.Secondary; w == nil || math.Abs(*w.UsedPercent-25) > 1e-9 || w.Duration != 10080 || w.Reset != 1799170835 {
		t.Fatalf("week: %+v", w)
	}
	// What is not known must never look like nothing used.
	for _, answer := range []string{
		``, `{}`, `[]`, `{"command":{"data":{"groups":[]}}}`,
		`{"command":{"data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h"}]}]}}}`,
		`{"command":{"data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1.5}]}]}}}`,
		`{"command":{"data":{"groups":[{"buckets":[{"id":"3p-5h","window":"5h","remaining_fraction":0.5}]}]}}}`,
	} {
		if limits, err := agyLimits([]byte(answer)); err == nil {
			t.Errorf("%s: %+v", answer, limits)
		}
	}
}
