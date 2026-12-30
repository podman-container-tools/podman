//go:build amd64 || arm64

package ignition

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"

	"github.com/sirupsen/logrus"
	"go.podman.io/podman/v6/pkg/machine/define"
	"go.podman.io/podman/v6/pkg/systemd/parser"
)

/*
	If this file gets too nuts, we can perhaps use existing go code
	to create ignition files.  At this point, the file is so simple
	that I chose to use structs and not import any code as I was
	concerned (unsubstantiated) about too much bloat coming in.

	https://github.com/openshift/machine-config-operator/blob/master/pkg/server/server.go
*/

const (
	PodmanDockerTmpConfPath = "/etc/tmpfiles.d/podman-docker.conf"
	DefaultIgnitionUserName = "core"
)

func GetNodeUsr(usrName string) NodeUser {
	return NodeUser{Name: &usrName}
}

func GetNodeGrp(grpName string) NodeGroup {
	return NodeGroup{Name: &grpName}
}

type DynamicIgnition struct {
	Name       string
	Key        string
	TimeZone   string
	UID        int
	VMName     string
	VMType     define.VMType
	WritePath  string
	Cfg        Config
	Rootful    bool
	NetRecover bool
	Rosetta    bool
	Swap       uint64
}

func (ign *DynamicIgnition) Write() error {
	b, err := json.Marshal(ign.Cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(ign.WritePath, b, 0o644)
}

func (ign *DynamicIgnition) getUsers() []PasswdUser {
	var users []PasswdUser

	isCoreUser := ign.Name == DefaultIgnitionUserName

	// if we are not using the 'core' user, we need to tell ignition to
	// not add it
	if !isCoreUser {
		coreUser := PasswdUser{
			Name:        DefaultIgnitionUserName,
			ShouldExist: new(false),
		}
		users = append(users, coreUser)
	}

	// Pin homeDir to the ostree/bootc layout (/var/home/...). Leaving it unset
	// makes Ignition default to /home/<user>, which breaks when /var is empty
	// at first boot or /home -> var/home is not yet usable for key drop.
	// Machine-os-bootc must NOT pre-create this user in the image: Ignition only
	// runs useradd --create-home for new users; existing users get SSH-key-only
	// updates and fail with permission denied under empty /var/home.
	userHome := "/var/home/" + ign.Name
	user := PasswdUser{
		Name:              ign.Name,
		HomeDir:           &userHome,
		SSHAuthorizedKeys: []SSHAuthorizedKey{SSHAuthorizedKey(ign.Key)},
		UID:               new(ign.UID),
		// Fedora bootc machine-os: wheel only (image sudoers %wheel NOPASSWD).
		// Not for non-Fedora guests; pairs with podman-machine-os bootc images.
		Groups: []Group{
			Group("wheel"),
		},
	}

	// set root SSH key (/root exists on machine-os-bootc)
	rootHome := "/root"
	root := PasswdUser{
		Name:              "root",
		HomeDir:           &rootHome,
		SSHAuthorizedKeys: []SSHAuthorizedKey{SSHAuthorizedKey(ign.Key)},
	}
	// add them all in
	users = append(users, user, root)

	return users
}

// GenerateIgnitionConfig
func (ign *DynamicIgnition) GenerateIgnitionConfig() error {
	if len(ign.Name) < 1 {
		ign.Name = DefaultIgnitionUserName
	}
	ignVersion := Ignition{
		Version: "3.2.0",
	}
	ignPassword := Passwd{
		Users: ign.getUsers(),
	}

	ignStorage := Storage{
		// Username-specific home/linger/containers.conf stay in Ignition so
		// --username != core works. Static links (podman.socket wants, docker ->
		// podman) are baked into machine-os-bootc.
		Directories: getDirs(ign.Name),
		Files:       getFiles(ign.Name, ign.UID, ign.Rootful, ign.VMType, ign.NetRecover, ign.Swap),
	}

	// Add or set the time zone for the machine
	if len(ign.TimeZone) > 0 {
		var err error
		tz := ign.TimeZone
		// local means the same as the host
		// look up where it is pointing to on the host
		if ign.TimeZone == "local" {
			if env, ok := os.LookupEnv("TZ"); ok {
				tz = env
			} else {
				tz, err = getLocalTimeZone()
				if err != nil {
					return fmt.Errorf("error getting local timezone: %w", err)
				}
			}
		}
		// getLocalTimeZone() can return empty string, do not add broken symlink in that case
		// coreos will default to UTC
		if tz == "" {
			logrus.Info("Unable to determine local timezone, machine will default to UTC")
		} else {
			tzLink := Link{
				Node: Node{
					Group:     GetNodeGrp("root"),
					Path:      "/etc/localtime",
					Overwrite: new(false),
					User:      GetNodeUsr("root"),
				},
				LinkEmbedded1: LinkEmbedded1{
					Hard: new(false),
					// We always want this value in unix form (../usr/share/zoneinfo) because this is being
					// set in the machine OS (always Linux) and systemd needs the relative symlink.  However,
					// filepath.join on windows will use a "\\" separator so use path.Join() which always
					// uses the slash.
					Target: path.Join("../usr/share/zoneinfo", tz),
				},
			}
			ignStorage.Links = append(ignStorage.Links, tzLink)
		}
	}

	// podman.socket enable, zincati disable, and rosetta-activation enable are
	// baked into machine-os images (presets / stubs). ready.service and virtiofs
	// mounts are still added by the provider after this.
	ignSystemd := Systemd{}

	// Only after all checks are done
	// it's ready create the ingConfig
	ign.Cfg = Config{
		Ignition: ignVersion,
		Passwd:   ignPassword,
		Storage:  ignStorage,
		Systemd:  ignSystemd,
	}
	return nil
}

func getDirs(usrName string) []Directory {
	// Create leaf dirs in order; Ignition can own parent dirs as root otherwise.
	// Use /var/home (bootc/ostree); /home -> var/home may not be usable yet.
	newDirs := []string{
		"/var/home/" + usrName + "/.config",
		"/var/home/" + usrName + "/.config/containers",
		"/var/home/" + usrName + "/.config/systemd",
		"/var/home/" + usrName + "/.config/systemd/user",
	}
	dirs := make([]Directory, len(newDirs))
	for i, d := range newDirs {
		dirs[i] = Directory{
			Node: Node{
				Group: GetNodeGrp(usrName),
				Path:  d,
				User:  GetNodeUsr(usrName),
			},
			DirectoryEmbedded1: DirectoryEmbedded1{Mode: new(0o755)},
		}
	}
	return dirs
}

func getFiles(usrName string, uid int, rootful bool, vmtype define.VMType, _ bool, swap uint64) []File {
	files := make([]File, 0)

	// Linger for whatever --username is (not only baked core).
	files = append(files, File{
		Node: Node{
			Group:     GetNodeGrp("root"),
			Path:      "/var/lib/systemd/linger/" + usrName,
			User:      GetNodeUsr("root"),
			Overwrite: new(true),
		},
		FileEmbedded1: FileEmbedded1{
			Contents: Resource{
				Source: EncodeDataURLPtr(""),
			},
			Mode: new(0o644),
		},
	})

	containers := `[containers]
netns="bridge"
pids_limit=0
`
	files = append(files, File{
		Node: Node{
			Group: GetNodeGrp(usrName),
			Path:  "/var/home/" + usrName + "/.config/containers/containers.conf",
			User:  GetNodeUsr(usrName),
			// useradd --create-home may already have copied skel; allow replace.
			Overwrite: new(true),
		},
		FileEmbedded1: FileEmbedded1{
			Append: nil,
			Contents: Resource{
				Source: EncodeDataURLPtr(containers),
			},
			Mode: new(0o744),
		},
	})

	// Prevent subUID from clashing with actual UID (host-chosen).
	subUID := 100000
	subUIDs := 1000000
	if uid >= subUID && uid < (subUID+subUIDs) {
		subUID = uid + 1
	}
	etcSubUID := fmt.Sprintf("%s:%d:%d\n", usrName, subUID, subUIDs)

	for _, sub := range []string{"/etc/subuid", "/etc/subgid"} {
		files = append(files, File{
			Node: Node{
				Group:     GetNodeGrp("root"),
				Path:      sub,
				User:      GetNodeUsr("root"),
				Overwrite: new(true),
			},
			FileEmbedded1: FileEmbedded1{
				Append: nil,
				Contents: Resource{
					Source: EncodeDataURLPtr(etcSubUID),
				},
				Mode: new(0o744),
			},
		})
	}

	// Set machine marker file to indicate podman what vmtype we are
	// operating under
	files = append(files, File{
		Node: Node{
			Group: GetNodeGrp("root"),
			// Files used to /etc/containers/podman-machine but had to be moved so we do not overmount it.
			Path: "/etc/podman-machine",
			User: GetNodeUsr("root"),
		},
		FileEmbedded1: FileEmbedded1{
			Append: nil,
			Contents: Resource{
				Source: EncodeDataURLPtr(fmt.Sprintf("%s\n", vmtype.String())),
			},
			Mode: new(0o644),
		},
	})

	// docker.sock -> podman.sock path depends on UID and rootful/rootless.
	files = append(files, File{
		Node: Node{
			Path: PodmanDockerTmpConfPath,
		},
		FileEmbedded1: FileEmbedded1{
			Append: nil,
			Contents: Resource{
				Source: EncodeDataURLPtr(GetPodmanDockerTmpConfig(uid, rootful, true)),
			},
			Mode: new(0o644),
		},
	})

	if swap > 0 {
		files = append(files, File{
			Node: Node{
				Path: "/etc/systemd/zram-generator.conf",
			},
			FileEmbedded1: FileEmbedded1{
				Append: nil,
				Contents: Resource{
					Source: EncodeDataURLPtr(fmt.Sprintf("[zram0]\nzram-size=%d\n", swap)),
				},
				Mode: new(0o644),
			},
		})
	}

	return files
}

func EncodeDataURLPtr(contents string) *string {
	return new(fmt.Sprintf("data:,%s", url.PathEscape(contents)))
}

func GetPodmanDockerTmpConfig(uid int, rootful bool, newline bool) string {
	// Derived from https://github.com/containers/podman/blob/main/contrib/systemd/system/podman-docker.conf
	podmanSock := "/run/podman/podman.sock"
	if !rootful {
		podmanSock = fmt.Sprintf("/run/user/%d/podman/podman.sock", uid)
	}
	suffix := ""
	if newline {
		suffix = "\n"
	}

	return fmt.Sprintf("L+  /run/docker.sock   -    -    -     -   %s%s", podmanSock, suffix)
}

type IgnitionBuilder struct {
	dynamicIgnition DynamicIgnition
	units           []Unit
}

// NewIgnitionBuilder generates a new IgnitionBuilder type using the
// base `DynamicIgnition` object
func NewIgnitionBuilder(dynamicIgnition DynamicIgnition) IgnitionBuilder {
	return IgnitionBuilder{
		dynamicIgnition,
		[]Unit{},
	}
}

// GenerateIgnitionConfig generates the ignition config
func (i *IgnitionBuilder) GenerateIgnitionConfig() error {
	return i.dynamicIgnition.GenerateIgnitionConfig()
}

// WithUnit adds systemd units to the internal `DynamicIgnition` config
func (i *IgnitionBuilder) WithUnit(units ...Unit) {
	i.dynamicIgnition.Cfg.Systemd.Units = append(i.dynamicIgnition.Cfg.Systemd.Units, units...)
}

// WithFile adds storage files to the internal `DynamicIgnition` config
func (i *IgnitionBuilder) WithFile(files ...File) {
	i.dynamicIgnition.Cfg.Storage.Files = append(i.dynamicIgnition.Cfg.Storage.Files, files...)
}

// WithDirectory adds storage directories to the internal `DynamicIgnition` config
func (i *IgnitionBuilder) WithDirectory(dirs ...Directory) {
	i.dynamicIgnition.Cfg.Storage.Directories = append(i.dynamicIgnition.Cfg.Storage.Directories, dirs...)
}

// WithLink adds storage links to the internal `DynamicIgnition` config
func (i *IgnitionBuilder) WithLink(links ...Link) {
	i.dynamicIgnition.Cfg.Storage.Links = append(i.dynamicIgnition.Cfg.Storage.Links, links...)
}

// UnitWantedByLink creates an Ignition storage symlink that enables a unit via
// <target>.wants/. Written in initrd to /sysroot so bootc/ostree guests do not
// need Ignition presets + ConditionFirstBoot (enabled:true alone only writes
// 20-ignition.preset on ostree).
func UnitWantedByLink(unitName, wantedByTarget string) Link {
	return Link{
		Node: Node{
			Group:     GetNodeGrp("root"),
			Path:      fmt.Sprintf("/etc/systemd/system/%s.wants/%s", wantedByTarget, unitName),
			User:      GetNodeUsr("root"),
			Overwrite: new(true),
		},
		LinkEmbedded1: LinkEmbedded1{
			Hard:   new(false),
			Target: "/etc/systemd/system/" + unitName,
		},
	}
}

// WithUnitWantedBy adds systemd units and enable symlinks. Clears Enabled so
// Ignition does not rely on presets for activation.
func (i *IgnitionBuilder) WithUnitWantedBy(wantedBy string, units ...Unit) {
	for _, u := range units {
		u.Enabled = nil
		i.WithUnit(u)
		i.WithLink(UnitWantedByLink(u.Name, wantedBy))
	}
}

// BuildWithIgnitionFile copies the provided ignition file into the internal
// `DynamicIgnition` write path
func (i *IgnitionBuilder) BuildWithIgnitionFile(ignPath string) error {
	inputIgnition, err := os.ReadFile(ignPath)
	if err != nil {
		return err
	}

	return os.WriteFile(i.dynamicIgnition.WritePath, inputIgnition, 0o644)
}

// Build writes the internal `DynamicIgnition` config to its write path
func (i *IgnitionBuilder) Build() error {
	logrus.Debugf("writing ignition file to %q", i.dynamicIgnition.WritePath)
	return i.dynamicIgnition.Write()
}

func (i *IgnitionBuilder) AddPlaybook(contents string, destPath string, username string) error {
	// create the ignition file object
	f := File{
		Node: Node{
			Group: GetNodeGrp(username),
			Path:  destPath,
			User:  GetNodeUsr(username),
		},
		FileEmbedded1: FileEmbedded1{
			Append: nil,
			Contents: Resource{
				Source: EncodeDataURLPtr(contents),
			},
			Mode: new(0o744),
		},
	}

	// call ignitionBuilder.WithFile
	// add the config file to the ignition object
	i.WithFile(f)

	unit := parser.NewUnitFile()
	unit.Add("Unit", "After", "ready.service")
	// Do not use ConditionFirstBoot: BIB disks ship a real /etc/machine-id, so
	// first-boot conditions never match. WithUnitWantedBy enables the unit;
	// Ignition itself only runs once (firstboot stamp).
	unit.Add("Service", "Type", "oneshot")
	unit.Add("Service", "User", username)
	unit.Add("Service", "Group", username)
	unit.Add("Service", "ExecStart", fmt.Sprintf("ansible-playbook %s", destPath))
	unit.Add("Install", "WantedBy", "multi-user.target")
	unitContents, err := unit.ToString()
	if err != nil {
		return err
	}

	i.WithUnitWantedBy("multi-user.target", Unit{
		Name:     "playbook.service",
		Contents: &unitContents,
	})

	return nil
}

func DefaultReadyUnitFile() parser.UnitFile {
	u := parser.NewUnitFile()
	u.Add("Unit", "After", "sshd.socket sshd.service")
	u.Add("Unit", "OnFailure", "emergency.target")
	u.Add("Unit", "OnFailureJobMode", "isolate")
	u.Add("Service", "Type", "oneshot")
	u.Add("Service", "RemainAfterExit", "yes")
	// multi-user.target.wants (not default.target.requires): fedora-bootc
	// aliases default.target -> graphical.target; enable links under default.target
	// are easy to miss. Pair with WithUnitWantedBy("multi-user.target", ...).
	u.Add("Install", "WantedBy", "multi-user.target")
	return *u
}
