package reviewrun

import (
	"slices"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestStopWordsAreTheOnesTheRunHistoryReads: the run history (core.ReviewRunList) shows a stop word only when it
// is one of core.ReviewStopWords, so a word added here and not there would vanish from the page. The two lists
// are held to the same set.
func TestStopWordsAreTheOnesTheRunHistoryReads(t *testing.T) {
	mine := []string{stopOff, stopNoProjects, stopTokens, stopDayCost, stopMonthCost}
	theirs := core.ReviewStopWords()
	slices.Sort(mine)
	slices.Sort(theirs)
	if !slices.Equal(mine, theirs) {
		t.Errorf("the run's stop words are %v and the history reads %v; keep core's reviewStopWords the same", mine, theirs)
	}
}
