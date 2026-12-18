package entities

// QuadletInstallOptions contains options to the `podman quadlet install` command
type QuadletInstallOptions struct {
	// Whether to reload systemd after installation is completed
	ReloadSystemd bool
	// Replace the installation even if the quadlet already exists
	Replace bool
	// The application to install the quadlet to
	Application string
}

// QuadletInstallReport contains the output of the `quadlet install` command
// including what files were successfully installed (and to where), what
// files errored (and why), and any warnings about the installation.
type QuadletInstallReport struct {
	// InstalledQuadlets is a map of the path of the quadlet file to be installed
	// to where it was installed to.
	InstalledQuadlets map[string]string
	// QuadletErrors is a map of the path of the quadlet file to be installed
	// to the error that occurred attempting to install it
	QuadletErrors map[string]error
	// Warnings contains non-fatal warnings about the installation, for
	// example when an installed Quadlet is shadowed by another Quadlet with
	// the same name that the Quadlet generator will use instead.
	Warnings []string
}

// QuadletListOptions contains options to the `podman quadlet list` command.
type QuadletListOptions struct {
	// Filters contains filters that will limit what Quadlets are displayed
	Filters []string
}

// QuadletPrintOptions contains options to the `podman quadlet print` command
type QuadletPrintOptions struct {
	// Application restricts the Quadlet to be printed to the one that
	// belongs to the given application. It is used to disambiguate Quadlet
	// names that match more than one Quadlet file in the search paths.
	Application string
}

const (
	// Quadlet does not have a corresponding loaded systemd unit.
	QuadletStatusNotLoaded = "Not loaded"
	// Quadlet is a template loaded into systemd (there is no status
	// to display in the same sense as for concrete units).
	QuadletStatusLoadedTemplate = "loaded template"
)

// A ListQuadlet is a single Quadlet to be listed by `podman quadlet list`
type ListQuadlet struct {
	// Name is the name of the Quadlet file
	Name string
	// UnitName is the name of the systemd unit created from the Quadlet.
	// May be empty if systemd has not be reloaded since it was installed.
	UnitName string
	// Path to the Quadlet on disk
	Path string
	// What is the status of the Quadlet - either values from systemd
	// (e.g. active/running), or podman-defined values "Not loaded"
	// and "loaded template".
	Status string
	// If multiple quadlets were installed together they will belong
	// to common App.
	App string
	// Pod is the pod Quadlet file referenced by Pod= in [Container]
	// Empty for quadlet types that do not support Pod=
	Pod string
	// Shadowed is set to true if the Quadlet file is shadowed by another
	// Quadlet file with the same name in a location the Quadlet generator
	// searches first. The generator uses the shadowing Quadlet and ignores
	// this one. Invalid Quadlet files never shadow other Quadlets, since
	// the generator skips them while looking for the first valid file with
	// a given name.
	Shadowed bool
}

// QuadletRemoveOptions contains parameters for removing Quadlets
type QuadletRemoveOptions struct {
	// Force indicates that running quadlets should be removed as well
	Force bool
	// All indicates all quadlets should be removed
	All bool
	// Ignore indicates that missing quadlets should not cause an error
	Ignore bool
	// ReloadSystemd determines whether systemd will be reloaded after the Quadlet is removed.
	ReloadSystemd bool
	// You can specify recursive when targeting an application
	Recursive bool
	// Application restricts the Quadlets to be removed to the ones that
	// belong to the given application. It is used to disambiguate Quadlet
	// names that match more than one Quadlet file in the search paths. It
	// cannot be combined with All.
	Application string
}

// QuadletRemoveReport contains the results of an operation to remove obe or more quadlets
type QuadletRemoveReport struct {
	// Removed is a list of quadlets that were successfully removed
	Removed []string
	// Errors is a map of Quadlet name to error that occurred during removal.
	Errors map[string]error
}
