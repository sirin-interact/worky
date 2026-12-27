package guard

import "testing"

func TestDo(t *testing.T) {
	ran := false
	if !Do("a test", func() { ran = true }) || !ran {
		t.Error("what goes well was not reported so")
	}
	if Do("a test", func() { panic("on purpose") }) {
		t.Error("a panic was reported as going well")
	}
}
