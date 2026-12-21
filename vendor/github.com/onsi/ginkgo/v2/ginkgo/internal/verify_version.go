package internal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/onsi/ginkgo/v2/formatter"
	"github.com/onsi/ginkgo/v2/types"
)

var versiorRe = regexp.MustCompile(`v(\d+\.\d+\.\d+)`)
var ginkgoV1ImportRe = regexp.MustCompile(`"github\.com/onsi/ginkgo(/[^v"][^"]*)?"`)

func VerifyCLIAndFrameworkVersion(suites TestSuites) {
	cliVersion := types.VERSION
	mismatches := map[string][]string{}
	v1Packages := []string{}

	for _, suite := range suites {
		if suiteImportsGinkgoV1(suite) {
			v1Packages = append(v1Packages, suite.PackageName)
			continue
		}

		cmd := exec.Command("go", "list", "-m", "github.com/onsi/ginkgo/v2")
		cmd.Dir = suite.Path
		output, err := cmd.CombinedOutput()
		if err != nil {
			continue
		}
		components := strings.Split(string(output), " ")
		if len(components) != 2 {
			continue
		}
		matches := versiorRe.FindStringSubmatch(components[1])
		if matches == nil || len(matches) != 2 {
			continue
		}
		libraryVersion := matches[1]
		if cliVersion != libraryVersion {
			mismatches[libraryVersion] = append(mismatches[libraryVersion], suite.PackageName)
		}
	}

	if len(v1Packages) > 0 {
		fmt.Println(formatter.F("{{red}}{{bold}}Ginkgo detected packages that import Ginkgo V1 instead of Ginkgo V2:{{/}}"))
		fmt.Println(formatter.Fi(1, "{{bold}}%s{{/}}", strings.Join(v1Packages, ", ")))
		fmt.Println("")
		fmt.Println(formatter.Fiw(1, formatter.COLS, "{{gray}}The Ginkgo V2 CLI does not support Ginkgo V1 suites.  Ginkgo will continue to attempt to run but you may see errors (including flag parsing errors).\n\nTo use Ginkgo V2, import\n  {{bold}}github.com/onsi/ginkgo/v2{{/}}{{gray}}\ninstead of\n  {{bold}}github.com/onsi/ginkgo{{/}}{{gray}}\nin your test files.  Learn more about migrating at https://onsi.github.io/ginkgo/MIGRATING_TO_V2\n{{/}}"))
	}

	if len(mismatches) == 0 {
		return
	}

	fmt.Println(formatter.F("{{red}}{{bold}}Ginkgo detected a version mismatch between the Ginkgo CLI and the version of Ginkgo imported by your packages:{{/}}"))

	fmt.Println(formatter.Fi(1, "Ginkgo CLI Version:"))
	fmt.Println(formatter.Fi(2, "{{bold}}%s{{/}}", cliVersion))
	fmt.Println(formatter.Fi(1, "Mismatched package versions found:"))
	for version, packages := range mismatches {
		fmt.Println(formatter.Fi(2, "{{bold}}%s{{/}} used by %s", version, strings.Join(packages, ", ")))
	}
	fmt.Println("")
	fmt.Println(formatter.Fiw(1, formatter.COLS, "{{gray}}Ginkgo will continue to attempt to run but you may see errors (including flag parsing errors) and should either update your go.mod or your version of the Ginkgo CLI to match.\n\nTo install the matching version of the CLI run\n  {{bold}}go install github.com/onsi/ginkgo/v2/ginkgo{{/}}{{gray}}\nfrom a path that contains a go.mod file.  Alternatively you can use\n  {{bold}}go run github.com/onsi/ginkgo/v2/ginkgo{{/}}{{gray}}\nfrom a path that contains a go.mod file to invoke the matching version of the Ginkgo CLI.\n\nIf you are attempting to test multiple packages that each have a different version of the Ginkgo library with a single Ginkgo CLI that is currently unsupported.\n{{/}}"))
}

func suiteImportsGinkgoV1(suite TestSuite) bool {
	files, _ := os.ReadDir(suite.Path)
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		contents, _ := os.ReadFile(filepath.Join(suite.Path, file.Name()))
		if ginkgoV1ImportRe.Match(contents) {
			return true
		}
	}
	return false
}
