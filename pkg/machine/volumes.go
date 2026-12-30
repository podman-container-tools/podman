package machine

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"

	"github.com/sirupsen/logrus"
	"go.podman.io/podman/v6/pkg/machine/vmconfigs"
)

// NFSSELinuxContext is what is used by NFS mounts, which is allowed
// access by container_t.  We need to fix the Fedora selinux policy
// to just allow access to virtiofs_t.
const NFSSELinuxContext = "system_u:object_r:nfs_t:s0"

type Volume interface {
	Kind() VolumeKind
}

type VolumeKind string

var (
	VirtIOFsVk VolumeKind = "virtiofs"
	NinePVk    VolumeKind = "9p"
)

type VirtIoFs struct {
	VolumeKind
	ReadOnly bool
	Source   string
	Tag      string
	Target   string
}

func (v VirtIoFs) Kind() string {
	return string(VirtIOFsVk)
}

// generateTag generates a tag for VirtIOFs mounts.
// AppleHV requires tags to be 36 bytes or fewer.
// SHA256 the path, then truncate to 36 bytes
func (v VirtIoFs) generateTag() string {
	sum := sha256.Sum256([]byte(v.Target))
	stringSum := hex.EncodeToString(sum[:])
	return stringSum[:36]
}

func (v VirtIoFs) ToMount() vmconfigs.Mount {
	return vmconfigs.Mount{
		ReadOnly: v.ReadOnly,
		Source:   v.Source,
		Tag:      v.Tag,
		Target:   v.Target,
		Type:     v.Kind(),
	}
}

// NewVirtIoFsMount describes a machine volume mount for virtio-fs.  With virtio-fs
// the source/target are described as a "shared dir".  With this style of volume mount
// the Tag is used as the descriptor value for the mount (in Linux).
func NewVirtIoFsMount(src, target string, readOnly bool) VirtIoFs {
	vfs := VirtIoFs{
		ReadOnly: readOnly,
		Source:   src,
		Target:   target,
	}
	vfs.Tag = vfs.generateTag()
	return vfs
}

func MountToVirtIOFs(mnt *vmconfigs.Mount) VirtIoFs {
	return VirtIoFs{
		VolumeKind: VirtIOFsVk,
		ReadOnly:   mnt.ReadOnly,
		Source:     mnt.Source,
		Tag:        mnt.Tag,
		Target:     mnt.Target,
	}
}

// bootcAllowedMountPrefixes are writable locations where Ignition / runtime
// mkdir can create mount points on ostree/bootc. Prefer /var/mnt (no /mnt
// symlink) and /var/home (not /home: ostree symlink; systemd rejects Where=
// through a symlink). Do not bake OS-specific roots like /Users or /private.
var bootcAllowedMountPrefixes = []string{
	"/var/mnt/",
	"/var/home/",
	"/var/folders/",
}

// NormalizeBootcMountTarget rewrites guest mount destinations that are not
// creatable on bootc/ostree into /var/mnt/...
//
// Intended for Fedora bootc machine-os (applehv / qemu / hyperv).
// Mac defaults /Users:/Users and /private:/private become /var/mnt/Users and
// /var/mnt/private so LocalAPI still translates via Source->Target. Keeps
// /etc/containers (host containers.conf share, Podman 6; /etc is writable on
// ostree). /home and /mnt are rewritten to /var/home and /var/mnt (symlink
// targets) so QEMU virtiofs units and Hyper-V 9p mkdir work on all platforms.
func NormalizeBootcMountTarget(target string) string {
	clean := path.Clean(target)
	if clean == "." || clean == "" {
		return target
	}
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}

	// /mnt/foo -> /var/mnt/foo (avoid depending on a /mnt symlink)
	if clean == "/mnt" {
		return "/var/mnt"
	}
	if rest, ok := strings.CutPrefix(clean, "/mnt/"); ok {
		remapped := "/var/mnt/" + rest
		logrus.Debugf("bootc: remapping machine volume target %q -> %q", clean, remapped)
		return remapped
	}

	// /home/foo -> /var/home/foo (ostree /home -> var/home; systemd Where= must
	// be canonical; required for QEMU virtiofs mount units on Linux).
	if clean == "/home" {
		return "/var/home"
	}
	if rest, ok := strings.CutPrefix(clean, "/home/"); ok {
		return "/var/home/" + rest
	}

	// Host ~/.config/containers -> guest /etc/containers (must stay here so guest
	// Podman reads the shared config). Guest machine drop-ins live under
	// /usr/share/containers/ so they survive the overmount.
	if clean == "/etc/containers" || strings.HasPrefix(clean, "/etc/containers/") {
		return clean
	}

	for _, prefix := range bootcAllowedMountPrefixes {
		if strings.HasPrefix(clean, prefix) {
			return clean
		}
	}
	switch clean {
	case "/var/mnt", "/var/home", "/var/folders":
		return clean
	}

	remapped := path.Join("/var/mnt", strings.TrimPrefix(clean, "/"))
	if remapped != clean {
		// Mac defaults (/Users, /private) are expected on every init: Debug.
		// Other top-level targets are unusual; Warn so users notice the rewrite.
		if isExpectedBootcDefaultRemap(clean) {
			logrus.Debugf("bootc: remapping machine volume target %q -> %q", clean, remapped)
		} else {
			logrus.Warnf("bootc: remapping machine volume target %q -> %q (use /var/mnt/...; top-level dirs are not creatable on ostree)", clean, remapped)
		}
	}
	return remapped
}

// isExpectedBootcDefaultRemap is true for host roots machines commonly share
// 1:1 on macOS (containers.conf machine.volumes defaults).
func isExpectedBootcDefaultRemap(clean string) bool {
	switch clean {
	case "/Users", "/private":
		return true
	}
	return strings.HasPrefix(clean, "/Users/") || strings.HasPrefix(clean, "/private/")
}

// BootcMountTargetNeedsIgnitionDir reports whether Ignition should create the
// mount-point directory under writable /var (e.g. /var/mnt, /var/home).
// /etc/containers already exists in the image; no Ignition mkdir (host share
// overmounts it).
func BootcMountTargetNeedsIgnitionDir(target string) bool {
	clean := path.Clean(target)
	if clean == "/etc/containers" || strings.HasPrefix(clean, "/etc/containers/") {
		return false
	}
	for _, prefix := range bootcAllowedMountPrefixes {
		base := strings.TrimSuffix(prefix, "/")
		if clean == base || strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	switch clean {
	case "/var/mnt", "/var/home", "/var/folders":
		return true
	}
	return false
}
