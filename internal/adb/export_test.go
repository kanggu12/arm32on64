package adb

import (
	"testing"
	"time"
)

// SetAnswerWithin gives devices less time to answer, for the rest of a test.
func SetAnswerWithin(t *testing.T, d time.Duration) {
	old := answerWithin
	answerWithin = d
	t.Cleanup(func() { answerWithin = old })
}
