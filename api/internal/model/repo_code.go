package model

import "time"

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

// MergeCommit is a merge commit on a branch's first-parent line: its full
// hash, committer time (UTC) and subject.
type MergeCommit struct {
	Hash        string
	CommittedAt time.Time
	Subject     string
}

// MergeCommitList holds merges newest first. Truncated is set when git's
// output hit the reader's cap, so the oldest are missing.
type MergeCommitList struct {
	Commits   []MergeCommit
	Truncated bool
}

// CodeCommit is one commit of a range: its full hash, its author's name, when
// it was authored (UTC) and its subject.
type CodeCommit struct {
	Hash       string
	Author     string
	AuthoredAt time.Time
	Subject    string
}

// CodeCommitList holds a range's commits newest first. Truncated is set when
// the range has more than the reader returns.
type CodeCommitList struct {
	Commits   []CodeCommit
	Truncated bool
}

// A diff file's status, as loom's diff gives it.
const (
	CodeDiffAdded    = "A"
	CodeDiffModified = "M"
	CodeDiffDeleted  = "D"
	CodeDiffRenamed  = "R"
	CodeDiffCopied   = "C"
)

// Why a diff file's hunks were left out.
const (
	CodeDiffOmittedLines  = "lines"  // the file has more hunk lines than the reader keeps for one
	CodeDiffOmittedBudget = "budget" // the diff's kept lines reached their limit before it
)

// CodeDiffHunk is one hunk of a file: its @@ line, its lines with their
// prefixes (' ', '+', '-' or '\'), and the indexes of the lines cut at the
// reader's line limit.
type CodeDiffHunk struct {
	Header string
	Lines  []string
	Cut    []int
}

// CodeDiffFile is one file of a diff, in loom's shape. OldPath is the path it
// was renamed or copied from, else "". Added and Removed are exact whether or
// not its hunks were kept; Omitted says why they were not, else "".
type CodeDiffFile struct {
	Path, OldPath  string
	Status         string
	Binary         bool
	Added, Removed int
	Hunks          []CodeDiffHunk
	Omitted        string
}

// CodeDiff is the files of a diff, in git's order. Truncated is set when it
// has more files than were listed.
type CodeDiff struct {
	Files     []CodeDiffFile
	Truncated bool
}

// CodeRef is a branch or tag read from a mirror, resolved to a commit. Name is
// "" when the commit was given by its hash.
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

// CodeSymbol is a symbol a language server found. Lines are 1-based and
// inclusive.
type CodeSymbol struct {
	Name      string // the symbol's own name, without an overload index
	NamePath  string // Serena's name path, e.g. "Circle/scale[1]"
	Kind      string // the LSP kind name Serena gives ("Function", "Method", ...)
	Path      string // repository-relative file; "" for a member (it shares its parent's)
	StartLine int
	EndLine   int
	Body      *string      // nil unless asked for
	Children  []CodeSymbol // members; nil when none
}

// CodeSymbolQuery is a symbol search. Path is "" (the whole repository), a file
// or a directory. Body asks for each symbol's source; Substring matches the
// name anywhere in a symbol's name rather than exactly.
type CodeSymbolQuery struct {
	Name, Path      string
	Body, Substring bool
}

// CodeSymbolOverview is the top-level symbols of one file. Path is the file
// asked about.
type CodeSymbolOverview struct {
	Commit    string
	Path      string
	Symbols   []CodeSymbol
	Truncated bool
}

// CodeSymbolMatches is the symbols a search found.
type CodeSymbolMatches struct {
	Commit    string
	Symbols   []CodeSymbol
	Truncated bool
}

// CodeSymbolReference is one place that refers to a symbol. Before and After
// are the snippet's context lines and are never nil. Symbol is the enclosing
// symbol (it has no Path and no Children), nil outside any.
type CodeSymbolReference struct {
	Path          string
	Line          int
	Text          string
	Before, After []string
	Symbol        *CodeSymbol
}

// CodeSymbolReferences is the references to a symbol.
type CodeSymbolReferences struct {
	Commit     string
	References []CodeSymbolReference
	Truncated  bool
}
