package core

import "github.com/djm56/cairnbook/internal/store"

// ReviewAgent is the reserved agent name of the AI review (CONTRACT §9 item 96, PLAN D47), the
// second named exception to §1.1 beside CollectorAgent. Only the review's own run writes as it, through
// ReviewRecommend (review_run.go), which builds its caller itself and is not reachable from a Service call. Every
// write that names it through callerFor or callerForUsage is invalid, and no key name or username may equal it.
const ReviewAgent = "ai-review"

// isReviewName reports whether name is ReviewAgent in any case. The comparison is folded as
// usernames and key names are (store.FoldUsername), so `AI-Review` is refused as `ai-review` is.
func isReviewName(name string) bool {
	return store.FoldUsername(name) == ReviewAgent
}
