package internal

import (
	"path/filepath"

	"github.com/onsi/ginkgo/v2/internal/focusfailures"
	"github.com/onsi/ginkgo/v2/types"
)

// ResolveFocusFailures makes the --focus-failures path absolute, since each suite runs in its own directory, and checks that the report can be read.
func ResolveFocusFailures(suiteConfig *types.SuiteConfig) error {
	if suiteConfig.FocusFailures == "" {
		return nil
	}
	path, err := filepath.Abs(suiteConfig.FocusFailures)
	if err != nil {
		return err
	}
	suiteConfig.FocusFailures = path
	_, err = focusfailures.ReadReport(path)
	return err
}
