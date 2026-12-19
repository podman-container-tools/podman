package internal

import (
	"go/build"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// BuildContextForTags applies the CLI's build tags, which override any tags in GOFLAGS.
func BuildContextForTags(tags string) build.Context {
	if tags == "" {
		tags = tagsFromGOFLAGS()
	}
	ctx := build.Default
	ctx.BuildTags = append(slices.Clone(ctx.BuildTags), strings.FieldsFunc(tags, func(r rune) bool {
		return strings.ContainsRune(", \t", r)
	})...)
	return ctx
}

// tagsFromGOFLAGS returns the build tags GOFLAGS sets, which go/build does not look at.
func tagsFromGOFLAGS() string {
	goflags, err := exec.Command("go", "env", "GOFLAGS").Output()
	if err != nil {
		goflags = []byte(os.Getenv("GOFLAGS"))
	}
	var tags string
	for flag := range strings.FieldsSeq(string(goflags)) {
		for _, prefix := range []string{"-tags=", "--tags="} {
			if value, ok := strings.CutPrefix(flag, prefix); ok {
				tags = value
			}
		}
	}
	return tags
}
