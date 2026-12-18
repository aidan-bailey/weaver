package model

import "time"

// GitHubPull is a pull request as GitHub's REST API reports it.
type GitHubPull struct {
	Number         int
	URL            string // html_url
	Title          string
	State          string // "open" or "closed", as GitHub says
	Merged         bool   // GitHub's merged, or merged_at set on a list row
	MergedAt       *time.Time
	MergeCommitSHA string
	HeadSHA        string
	HeadRef        string
	BaseRef        string
	Mergeable      *bool // nil while GitHub has not computed it
	MergeableState string
	UpdatedAt      time.Time
}

// GitHubPullPatch is the change a PATCH to a pull request makes. A nil field
// is left as it is.
type GitHubPullPatch struct {
	State *string // "open" or "closed"
	Title *string
	Body  *string
}
