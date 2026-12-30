package model

import (
	"time"

	"github.com/google/uuid"
)

// Why a code graph build failed. The keys are stored in
// repository_code_graphs.error_key, the API answers with them and they are
// translated as errors.<key>, so never rename one.
const (
	CodeGraphErrExtractorMissing = "code_graph_extractor_missing"
	CodeGraphErrExtractorBlocked = "code_graph_extractor_blocked"
	CodeGraphErrExtractorVersion = "code_graph_extractor_version"
	CodeGraphErrTimeout          = "code_graph_timeout"
	CodeGraphErrTooLarge         = "code_graph_too_large"
	CodeGraphErrExtractFailed    = "code_graph_extract_failed"
)

// CodeGraphClaim is a repository whose code graph a worker has leased; Token
// must accompany the result so a write from a lost lease is a no-op.
type CodeGraphClaim struct {
	RepositoryID uuid.UUID
	Commit       string // the mirror's head when claimed, the commit to build
	Token        uuid.UUID
}

// CodeGraphBuild is one successful build of a repository's code graph.
type CodeGraphBuild struct {
	Commit, ExtractorVersion        string
	FormatVersion, Files, FilesRead int
	Data                            []byte // codegraph's stored form
}

// CodeGraphStored is the code graph a repository has.
type CodeGraphStored struct {
	CodeGraphBuild
	BuiltAt time.Time
}

// CodeGraphState is everything stored about a repository's code graph but the
// graph.
type CodeGraphState struct {
	HeadCommit            string // the mirror's; "" before the first sync and for an empty repository
	Commit                string // the graph's; "" without one
	BuiltAt               time.Time
	FormatVersion         int
	Building              bool   // a worker holds the lease
	ErrorKey, ErrorCommit string // the last build's failure; "" when it succeeded, and while Building
}
