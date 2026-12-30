package claude

import (
	"testing"
	"time"
)

// SetLimits sets how long a message that no turn begins with keeps Claude busy,
// and is shown.
func SetLimits(t *testing.T, next, missed time.Duration) {
	n, m := nextLimit, missedLimit
	nextLimit, missedLimit = next, missed
	t.Cleanup(func() { nextLimit, missedLimit = n, m })
}
