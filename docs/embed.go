// Package docs holds the one document the site shows, and its picture. They live
// here because
// go:embed cannot reach outside a package's own directory, and a copy of the
// findings elsewhere would drift from this one.
package docs

import _ "embed"

// Findings is findings.md, shown by the site at /findings.
//
//go:embed findings.md
var Findings string

// Chart is the picture findings.md shows, written by cmd/findingschart.
//
//go:embed img/findings.svg
var Chart string
