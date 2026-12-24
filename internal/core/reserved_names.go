package core

import "github.com/djm56/cairnbook/internal/store"

// ReviewAgent is the reserved agent name of the AI review (CONTRACT §9 item 96, PLAN D47), the
// second named exception to §1.1 beside CollectorAgent. Nothing writes as it yet: the review's
// scheduler (M6.8 item 6, later cuts) will need its own caller path, as usage_report has
// callerForUsage. Until then every write that names it is invalid, and no key name or username
// may equal it.
const ReviewAgent = "ai-review"

// isReviewName reports whether name is ReviewAgent in any case. The comparison is folded as
// usernames and key names are (store.FoldUsername), so `AI-Review` is refused as `ai-review` is.
func isReviewName(name string) bool {
	return store.FoldUsername(name) == ReviewAgent
}
