package session

import (
	"strings"
	"testing"
)

func TestTaskGuideSpeaksTheLanguageOfTheRequest(t *testing.T) {
	for prompt, start := range map[string]string{
		"Check the failing test":         "Do only what is asked",
		"실패한 테스트 확인해줘":                   "요청 범위만",
		"daemon.go의 lint 고쳐줘":            "요청 범위만",
		"直して":                            "Do only what is asked",
		"rename “café” to cafe in $PATH": "Do only what is asked",
	} {
		if guide := taskGuide(prompt); !strings.HasPrefix(guide, start) || !strings.HasSuffix(guide, "\n") {
			t.Errorf("%q got %q", prompt, guide)
		}
	}
}
