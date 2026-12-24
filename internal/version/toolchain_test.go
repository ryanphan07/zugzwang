package version

import (
	"os"
	"regexp"
	"testing"
)

// The images build with the Go release go.mod names, so CI and the deployed
// binaries share one toolchain.
func TestImagesUseGoModVersion(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go (\S+)$`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no go line")
	}
	want := string(m[1])
	image := regexp.MustCompile(`(?m)^FROM golang:(\S+?)-bookworm\b`)
	for _, path := range []string{"Dockerfile", "engine/Dockerfile", "loadtest/site/Dockerfile"} {
		t.Run(path, func(t *testing.T) {
			file, err := os.ReadFile("../../" + path)
			if err != nil {
				t.Fatal(err)
			}
			m := image.FindSubmatch(file)
			if m == nil {
				t.Fatal("no golang:<version>-bookworm stage")
			}
			if got := string(m[1]); got != want {
				t.Errorf("image has Go %s, go.mod has %s", got, want)
			}
		})
	}
}
