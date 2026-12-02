package internal

import (
	"fmt"
	"strings"
)

// SuiteEntrypoint is set at link time by the Ginkgo CLI (via -ldflags -X) to a marker that names the Test function that calls RunSpecs.
// It is empty in binaries that were not built by the CLI.
var SuiteEntrypoint string

// SuiteEntrypointWarning returns a warning if the stamped entrypoint disagrees with the name of the test that called RunSpecs.
// t is the value passed to RunSpecs; only a *testing.T-style Name() string method is consulted.
func SuiteEntrypointWarning(stamp string, t any) string {
	open, closing := strings.IndexByte(stamp, '['), strings.LastIndexByte(stamp, ']')
	if open < 0 || closing <= open+1 {
		return ""
	}
	stamped := stamp[open+1 : closing]

	named, ok := t.(interface{ Name() string })
	if !ok {
		return ""
	}
	actual, _, _ := strings.Cut(named.Name(), "/")
	if actual == stamped {
		return ""
	}

	return fmt.Sprintf("Ginkgo CLI warning: this suite was built expecting RunSpecs to be called from %s, but it was called from %s.\n"+
		"Parallel processes other than #1 were told to run only %s and may not run any specs.\n"+
		"Set GINKGO_RUN_GO_TESTS_ON_ALL_PROCS=1 to disable this filtering.", stamped, actual, stamped)
}
