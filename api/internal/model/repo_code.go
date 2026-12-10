package model

// The Code* types describe what the assistant reads from a repository's bare
// git mirror. They carry no JSON tags: the handler shapes the response.

// Tree entry types.
const (
	CodeEntryFile      = "file"
	CodeEntryDir       = "dir"
	CodeEntrySymlink   = "symlink"
	CodeEntrySubmodule = "submodule"
)

// CodeBranch is one branch of a mirror and the commit it points at.
type CodeBranch struct {
	Name   string
	Commit string
}

// CodeRefList is a mirror's branches and tags, sorted by name, and its
// default branch. Truncated is set when either list hit its output cap.
type CodeRefList struct {
	DefaultBranch string
	Branches      []CodeBranch
	Tags          []CodeBranch
	Truncated     bool
}

// CodeRef is a branch or tag read from a mirror, resolved to a commit.
type CodeRef struct {
	Name   string // the branch or tag read
	Commit string
}

// CodeTreeEntry is one directory entry. Size is nil except for files.
type CodeTreeEntry struct {
	Path string
	Type string
	Size *int64
}

// CodeTree is a directory listing of Path. Truncated is set when the listing was cut
// at the entry limit.
type CodeTree struct {
	Path      string // the listed path, cleaned; "" is the repository root
	Entries   []CodeTreeEntry
	Truncated bool
}

// CodeFileRange selects lines of a file, 1-based and inclusive. 0 is unset.
type CodeFileRange struct {
	StartLine, EndLine int
}

// CodeFile is a file's content, or just its facts when it is binary.
type CodeFile struct {
	Size       int64
	Binary     bool
	Content    string
	TotalLines int
	StartLine  int
	EndLine    int
	Truncated  bool
}

// MaxCodeSearchContext is the most context lines a search returns on each side
// of a match.
const MaxCodeSearchContext = 5

// CodeSearchOptions narrows a search. Path limits it to one directory or file.
// Context is how many lines before and after each match to return with it, 0
// to MaxCodeSearchContext.
type CodeSearchOptions struct {
	Path       string
	Regex      bool
	IgnoreCase bool
	Context    int
}

// CodeMatch is one matching line. Before and After are the lines just before
// and after it, in file order, up to the search's Context of each (fewer at
// the start or end of the file); both are nil when Context is 0.
type CodeMatch struct {
	Path   string
	Line   int
	Text   string
	Before []string
	After  []string
}

// CodeSearchResult is the matches of a search. Truncated is set when a limit
// cut it short.
type CodeSearchResult struct {
	Matches   []CodeMatch
	Truncated bool
}
