// Package codegraph holds what Weaver knows about the code graph of a repository.
package codegraph

import _ "embed"

// ExtractorVersion is the graphify release that builds the graphs. api/graphify/uv.lock installs
// it in the worker's image; after changing it, run scripts/record-code-graph-sample.sh.
const ExtractorVersion = "0.9.138"

// FormatVersion is the version of a stored graph. Raise it whenever the stored form, or what
// FromGraphify keeps, changes: a graph of another version is built again.
const FormatVersion = 1

// ignoreText is the .graphifyignore written beside an export. It names the project files that
// graphify reads only to resolve imports, so that they give no nodes.
//
//go:embed graphifyignore
var ignoreText string
