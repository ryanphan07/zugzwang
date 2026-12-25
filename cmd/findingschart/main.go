// Command findingschart rewrites docs/img/findings.svg from the numbers in
// METRICS.md and docs/findings.md. Run it from the repository root.
package main

import (
	"log"
	"os"

	"github.com/ryanphan07/zugzwang/internal/findingschart"
)

func main() {
	metrics, err := os.ReadFile("METRICS.md")
	if err != nil {
		log.Fatal(err)
	}
	findings, err := os.ReadFile("docs/findings.md")
	if err != nil {
		log.Fatal(err)
	}
	svg, err := findingschart.Render(string(metrics), string(findings))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("docs/img/findings.svg", []byte(svg), 0o644); err != nil {
		log.Fatal(err)
	}
}
