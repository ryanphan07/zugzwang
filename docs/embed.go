// Package docs holds the one document the site shows. It lives here because
// go:embed cannot reach outside a package's own directory, and a copy of the
// findings elsewhere would drift from this one.
package docs

import _ "embed"

// Findings is findings.md, shown by the site at /findings.
//
//go:embed findings.md
var Findings string
