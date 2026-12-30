package codegraph

import "strconv"

// Kind says what a node is.
type Kind uint8

const (
	KindFile Kind = iota
	KindFunction
	KindDefinition // anything else a file defines: a type, a table, a constant
)

func (k Kind) String() string {
	switch k {
	case KindFile:
		return "file"
	case KindFunction:
		return "function"
	default:
		return "definition"
	}
}

// Node is a file, or something a file defines.
type Node struct {
	ID, Name, Path string // Name as printed: a method carries its type, "PushService.Notify()"
	Line           int    // 1-based; 0 for a file
	Kind           Kind
	Comment        string // at most 400 characters, on one line
	Group          int    // index into Graph.Groups
}

// Where is "path:line", or the path alone when Line is 0.
func (n Node) Where() string {
	if n.Line == 0 {
		return n.Path
	}
	return n.Path + ":" + strconv.Itoa(n.Line)
}

// Link says how one node uses another.
type Link struct {
	From, To int    // indexes into Graph.Nodes
	Relation string // graphify's word (calls, imports_from), or Weaver's implemented_by
	Guess    bool
}

// Group is a set of nodes that belong together.
type Group struct{ ID, Name, Place string }

// Graph is the code graph of one commit.
type Graph struct {
	Nodes  []Node // by ID
	Links  []Link // by From, then To; at most one for a pair of nodes, none from a node to itself
	Groups []Group
}

// FilesRead counts the distinct paths among the nodes.
func (g *Graph) FilesRead() int {
	paths := make(map[string]bool)
	for _, n := range g.Nodes {
		paths[n.Path] = true
	}
	return len(paths)
}
