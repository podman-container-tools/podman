//go:build !remote && (linux || freebsd)

package abi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/coreos/go-systemd/v22/dbus"
	"github.com/sirupsen/logrus"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/domain/entities"
	"go.podman.io/podman/v6/pkg/rootless"
	"go.podman.io/podman/v6/pkg/systemd/parser"
	systemdquadlet "go.podman.io/podman/v6/pkg/systemd/quadlet"
	"go.podman.io/podman/v6/pkg/util"
)

type QuadletFilter func(q *entities.ListQuadlet) bool

func generateQuadletFilter(filter string, filterValues []string) (QuadletFilter, error) {
	switch filter {
	case "name":
		return func(q *entities.ListQuadlet) bool {
			res := util.StringMatchRegexSlice(q.Name, filterValues)
			return res
		}, nil
	case "status":
		return func(q *entities.ListQuadlet) bool {
			res := util.StringMatchRegexSlice(q.Status, filterValues)
			return res
		}, nil
	case "app":
		return func(q *entities.ListQuadlet) bool {
			res := util.StringMatchRegexSlice(q.App, filterValues)
			return res
		}, nil
	case "pod":
		return func(q *entities.ListQuadlet) bool {
			res := util.StringMatchRegexSlice(q.Pod, filterValues)
			return res
		}, nil
	default:
		return nil, fmt.Errorf("%s is not a valid filter", filter)
	}
}

func generateQuadletFilters(filters []string) (QuadletFilter, error) {
	// Create filter functions
	filterFuncs := make([]QuadletFilter, 0, len(filters))
	filterMap := make(map[string][]string)
	for _, f := range filters {
		fname, filter, hasFilter := strings.Cut(f, "=")
		if !hasFilter {
			return nil, fmt.Errorf("invalid filter %q", f)
		}
		filterMap[fname] = append(filterMap[fname], filter)
	}
	for fname, filter := range filterMap {
		filterFunc, err := generateQuadletFilter(fname, filter)
		if err != nil {
			return nil, err
		}
		filterFuncs = append(filterFuncs, filterFunc)
	}

	return func(q *entities.ListQuadlet) bool {
		for _, filterFunc := range filterFuncs {
			if !filterFunc(q) {
				return false
			}
		}
		return true
	}, nil
}

// getQuadlets returns the paths of all Quadlet files directly stored in the
// given directory, as selected by systemdquadlet.GetUnitFilesInDir - the same
// selection the Quadlet generator applies when loading unit files.
// Subdirectories are not scanned; callers must pass every directory that
// should be searched for Quadlets, e.g. all directories returned by
// systemdquadlet.GetUnitDirs. Directories that cannot be read are warned
// about and skipped instead of failing the whole listing.
func getQuadlets(dir string) []string {
	files, err := systemdquadlet.GetUnitFilesInDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logrus.Warnf("Error reading Quadlet directory %s: %v", dir, err)
		}
		return nil
	}

	return files
}

// getQuadletApplication returns the name of the application the Quadlet at
// the given path belongs to, or an empty string if it does not belong to
// one. An application is a group of Quadlets stored in a subdirectory of a
// root unit directory; the application name is the first path component of
// the Quadlet's path relative to the root unit directory it is stored in.
func getQuadletApplication(rootDirs []string, quadletPath string) string {
	base := filepath.Base(quadletPath)

	var app string
	var appRelLen int

	for _, root := range rootDirs {
		rel, err := filepath.Rel(root, quadletPath)
		if err != nil {
			continue
		}

		// The Quadlet is stored directly in this root directory and
		// therefore not part of an application. This also makes sure
		// that, e.g., a rootless Quadlet stored in its own user's UID
		// directory is not reported as part of an application named
		// after that directory.
		if rel == "." || rel == base {
			return ""
		}

		// The Quadlet is not stored within this root directory.
		if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}

		// A Quadlet can be nested in multiple root directories (for
		// rootless users both the "users" directory and the user's own
		// UID directory are roots); the deepest root directory wins,
		// which is the one with the shortest relative path.
		if appRelLen == 0 || len(rel) < appRelLen {
			appRelLen = len(rel)
			app, _, _ = strings.Cut(rel, string(os.PathSeparator))
		}
	}

	return app
}

// collectQuadlets scans the given Quadlet directories and returns reports
// for all Quadlets found, in search path order, together with the unique
// service names they generate (split into concrete and template unit
// names, in discovery order).
//
// Multiple Quadlet files can share the same file name: the Quadlet
// generator uses the first file with a given name in search path order and
// silently ignores later ones. We keep all of them so that `podman quadlet
// list` shows every Quadlet file on disk and `podman quadlet rm` can remove
// all of them. Reports are returned in search path order and later
// duplicates are marked as shadowed in the returned reports. Like the
// generator, a file name is only considered taken once a file with that
// name was successfully parsed; an invalid Quadlet file does not shadow
// later files with the same name. reportsByService maps each service name
// to all Quadlets generating it.
func collectQuadlets(quadletDirs, rootDirs []string) (reports []*entities.ListQuadlet, reportsByService map[string][]*entities.ListQuadlet, concreteServiceNames, templateServiceNames []string) {
	reportsByService = make(map[string][]*entities.ListQuadlet)
	seenServiceNames := make(map[string]struct{})
	// Quadlet file names for which the generator found a valid Quadlet
	// file earlier in search path order; later files with the same name
	// are shadowed and ignored by the generator.
	seenFileNames := make(map[string]struct{})

	// for every quadlet dir, let's get the quadlets
	for _, dir := range quadletDirs {
		quadlets := getQuadlets(dir)

		// for every quadlet we found, let's get the corresponding service name
		for _, quadlet := range quadlets {
			basename := filepath.Base(quadlet)

			// A Quadlet stored in a subdirectory of a root unit directory
			// is part of the application named after that subdirectory.
			app := getQuadletApplication(rootDirs, quadlet)

			report := &entities.ListQuadlet{
				Name: basename,
				Path: quadlet,
				App:  app,
				// The status is filled in below once systemd has been
				// queried; Quadlets whose status we cannot determine
				// (e.g. because the Quadlet file is invalid) keep a
				// status set here or below.
				Status: entities.QuadletStatusNotLoaded,
			}
			if _, seen := seenFileNames[basename]; seen {
				report.Shadowed = true
			}
			reports = append(reports, report)

			serviceName, unit, err := getQuadletServiceNameAndUnit(quadlet)
			if err != nil {
				report.Status = err.Error()
				continue
			}
			// The file was parsed successfully, so the generator will
			// use it for this file name and shadow any later files with
			// the same name.
			seenFileNames[basename] = struct{}{}

			if pod, ok := unit.Lookup(systemdquadlet.ContainerGroup, systemdquadlet.KeyPod); ok {
				report.Pod = pod
			}

			// Query systemd for each service name only once, even if
			// multiple Quadlets generate it.
			if _, seen := seenServiceNames[serviceName]; !seen {
				seenServiceNames[serviceName] = struct{}{}
				if systemdquadlet.IsTemplateUnitFileName(serviceName) {
					templateServiceNames = append(templateServiceNames, serviceName)
				} else {
					concreteServiceNames = append(concreteServiceNames, serviceName)
				}
			}
			reportsByService[serviceName] = append(reportsByService[serviceName], report)
		}
	}

	return reports, reportsByService, concreteServiceNames, templateServiceNames
}

func getAllQuadlets(ctx context.Context, conn *dbus.Conn) ([]*entities.ListQuadlet, error) {
	isRootless := rootless.IsRootless()

	// Get the paths of all quadlets available to the current user. These are
	// the exact same directories the Quadlet generator scans when generating
	// unit files, including its filtering of directories that do not contain
	// Quadlets for the current user. For example, when running as root, the
	// "users" subdirectories of the system unit directories and all their
	// contents are ignored because they are handled by the user generator.
	quadletDirs := systemdquadlet.GetUnitDirs(isRootless, true)

	// The root unit directories are needed to determine the application a
	// Quadlet belongs to.
	rootDirs := systemdquadlet.GetUnitDirs(isRootless, false)

	reports, reportsByService, concreteServiceNames, templateServiceNames := collectQuadlets(quadletDirs, rootDirs)

	// Get status of concrete systemd units with given names.
	if len(concreteServiceNames) > 0 {
		statuses, err := conn.ListUnitsByNamesContext(ctx, concreteServiceNames)
		if err != nil {
			return nil, fmt.Errorf("querying systemd for unit status: %w", err)
		}
		if len(statuses) != len(concreteServiceNames) {
			logrus.Warnf("Queried for %d services but received %d responses", len(concreteServiceNames), len(statuses))
		}

		for _, unitStatus := range statuses {
			for _, report := range reportsByService[unitStatus.Name] {
				logrus.Debugf("Unit %s has status %s %s %s", unitStatus.Name, unitStatus.LoadState, unitStatus.ActiveState, unitStatus.SubState)
				report.UnitName = unitStatus.Name

				// Unit is not loaded
				if unitStatus.LoadState != "loaded" {
					report.Status = entities.QuadletStatusNotLoaded
				} else {
					report.Status = fmt.Sprintf("%s/%s", unitStatus.ActiveState, unitStatus.SubState)
				}
			}
		}
	}

	// Uninstantiated template units need to be handled separately, because
	// ListUnitsBy* functions do not return anything for templates.
	if len(templateServiceNames) > 0 {
		unitFiles, err := conn.ListUnitFilesByPatternsContext(ctx, []string{}, templateServiceNames)
		if err != nil {
			return nil, fmt.Errorf("querying systemd for unit file: %w", err)
		}
		unitFilesFound := make(map[string]struct{})
		for _, unitFile := range unitFiles {
			unitFilesFound[filepath.Base(unitFile.Path)] = struct{}{}
		}
		for _, templateServiceName := range templateServiceNames {
			for _, report := range reportsByService[templateServiceName] {
				report.UnitName = templateServiceName

				if _, ok := unitFilesFound[templateServiceName]; ok {
					report.Status = entities.QuadletStatusLoadedTemplate
				} else {
					report.Status = entities.QuadletStatusNotLoaded
				}
			}
		}
	}

	// Every report either carries an error status (invalid Quadlet file) or
	// got its status from one of the systemd queries above, because systemd
	// returns a status for every unit name we ask for, even if the unit is
	// not loaded.

	return reports, nil
}

// isUnitActive returns true if a systemd unit in the given ActiveState
// is considered active, meaning it is running or is in the process of
// starting, stopping or reloading. Units in any of these states must be
// stopped before the Quadlet they were created from can be removed.
func isUnitActive(activeState string) bool {
	switch activeState {
	case "active", "activating", "deactivating", "reloading":
		return true
	}
	return false
}

// quadletUnitActive returns true if the systemd unit created from the
// Quadlet is in an active state. The unitStatus is the systemd
// "ActiveState/SubState" string reported by `podman quadlet list`.
func quadletUnitActive(unitStatus string) bool {
	activeState, _, _ := strings.Cut(unitStatus, "/")
	return isUnitActive(activeState)
}

func removeQuadlet(ctx context.Context, conn *dbus.Conn, quadlet *entities.ListQuadlet, force bool) error {
	if quadletUnitActive(quadlet.Status) {
		if !force {
			return fmt.Errorf("quadlet %s is active (%s) and force is not set, refusing to remove: %w", quadlet.Name, quadlet.Status, define.ErrQuadletRunning)
		}
		logrus.Debugf("Going to stop systemd unit %s (Quadlet %s)", quadlet.Name, quadlet.Path)

		ch := make(chan string)
		if _, err := conn.StopUnitContext(ctx, quadlet.UnitName, "replace", ch); err != nil {
			return fmt.Errorf("stopping quadlet %s: %w", quadlet.Name, err)
		}

		logrus.Debugf("Waiting for systemd unit %s to stop", quadlet.Name)
		stopResult := <-ch
		if stopResult != "done" && stopResult != "skipped" {
			return fmt.Errorf("unable to stop quadlet %s: %s", quadlet.Name, stopResult)
		}
	}
	if quadlet.Status == entities.QuadletStatusLoadedTemplate {
		if err := stopLoadedTemplateInstances(ctx, conn, quadlet, force); err != nil {
			return err
		}
	}

	return os.Remove(quadlet.Path)
}

// stopLoadedTemplateInstances handles the running instances of a template.
// If force is set, the instances are stopped and error is returned on failure.
// If force is not set, stopping is refused and error is returned on running instances.
func stopLoadedTemplateInstances(ctx context.Context, conn *dbus.Conn, quadlet *entities.ListQuadlet, force bool) error {
	extension := filepath.Ext(quadlet.UnitName)

	// The regular expression in this pattern matches the template itself as well, but the
	// ListUnitsBy* functions do not return anything for templates.
	instancePattern := strings.TrimSuffix(quadlet.UnitName, extension) + "*" + extension
	instances, err := conn.ListUnitsByPatternsContext(ctx, []string{}, []string{instancePattern})
	if err != nil {
		return fmt.Errorf("querying systemd for instances of %q: %w", quadlet.UnitName, err)
	}

	var runningInstanceErrors []error
	for _, instanceStatus := range instances {
		properties, err := conn.GetUnitPropertiesContext(ctx, instanceStatus.Name)
		if err != nil {
			logrus.Errorf("getting unit properties for %q: %v", instanceStatus.Name, err)
			continue
		}

		sourcePath, ok := properties["SourcePath"].(string)
		if !ok || sourcePath == "" {
			logrus.Warnf("source path not found for unit %q", instanceStatus.Name)
			continue
		}

		if filepath.Clean(sourcePath) != filepath.Clean(quadlet.Path) {
			// Nothing to do here if the unit is not associated with this quadlet
			continue
		}

		if instanceStatus.LoadState != "loaded" {
			// Nothing to do here if the instance is not loaded
			continue
		}

		if isUnitActive(instanceStatus.ActiveState) {
			if !force {
				runningInstanceErrors = append(runningInstanceErrors, fmt.Errorf("template %q has running instance %q and force is not set, refusing to remove: %w", quadlet.Name, instanceStatus.Name, define.ErrQuadletRunning))
				continue
			}
			logrus.Debugf("Going to stop systemd unit %q (Instance of template %q)", instanceStatus.Name, quadlet.Name)

			ch := make(chan string)
			if _, err := conn.StopUnitContext(ctx, instanceStatus.Name, "replace", ch); err != nil {
				runningInstanceErrors = append(runningInstanceErrors, fmt.Errorf("stopping instance %q of template %q: %w", instanceStatus.Name, quadlet.Name, err))
				continue
			}

			logrus.Debugf("Waiting for systemd unit %q to stop", instanceStatus.Name)
			stopResult := <-ch
			if stopResult != "done" && stopResult != "skipped" {
				runningInstanceErrors = append(runningInstanceErrors, fmt.Errorf("unable to stop instance %q of template %q: %q", instanceStatus.Name, quadlet.Name, stopResult))
			}
		}
	}

	if len(runningInstanceErrors) > 0 {
		return errors.Join(runningInstanceErrors...)
	}

	return nil
}

// getQuadletServiceNameAndUnit parses a Quadlet file and returns both the
// generated systemd service name and the parsed unit file.
func getQuadletServiceNameAndUnit(quadletPath string) (string, *parser.UnitFile, error) {
	unit, err := parser.ParseUnitFile(quadletPath)
	if err != nil {
		return "", nil, fmt.Errorf("parsing Quadlet file %s: %w", quadletPath, err)
	}

	serviceName, err := systemdquadlet.GetUnitServiceName(unit)
	if err != nil {
		return "", nil, fmt.Errorf("generating service name for Quadlet %s: %w", filepath.Base(quadletPath), err)
	}
	return serviceName + ".service", unit, nil
}

func getApplicationPath(app string) (string, error) {
	// Get the root paths of all quadlets available to the current user
	quadletDirs := systemdquadlet.GetUnitDirs(rootless.IsRootless(), false)

	// for every quadlet dir, let's get the quadlets
	for _, dir := range quadletDirs {
		// Avoiding using filepath.join with "app", as it may lead to
		// path traversal attack
		files, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return "", err
		}

		for _, file := range files {
			if file.IsDir() && file.Name() == app {
				return filepath.Join(dir, file.Name()), nil
			}
		}
	}
	return "", fmt.Errorf("application %s not found", app)
}

func validateApplicationName(baseDir string, application string) error {
	if !filepath.IsAbs(baseDir) {
		return fmt.Errorf("base directory must be an absolute path")
	}

	if len(application) == 0 {
		return fmt.Errorf("application name cannot be empty")
	}

	if strings.Contains(application, string(os.PathSeparator)) {
		return fmt.Errorf("invalid application name")
	}

	if application == "." || application == ".." {
		return fmt.Errorf("invalid application name")
	}

	joined := filepath.Join(baseDir, application)

	fullAbs, err := filepath.Abs(joined)
	if err != nil {
		return err
	}

	if !strings.HasPrefix(fullAbs, baseDir+string(os.PathSeparator)) {
		return fmt.Errorf("invalid application name, must be a subdirectory of the base directory")
	}

	if systemdquadlet.IsExtSupported(application) {
		return fmt.Errorf("invalid application name, names can't end end with a quadlet extension")
	}

	return nil
}
