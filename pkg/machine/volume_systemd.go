package machine

import (
	"fmt"

	"go.podman.io/podman/v6/pkg/machine/ignition"
	"go.podman.io/podman/v6/pkg/systemd/parser"
)

// GenerateSystemDFilesForVirtiofsMounts generates systemd mount units for
// virtiofs volumes, plus Ignition directories for creatable mount points.
//
// After NormalizeBootcMountTarget, targets live under /var/mnt, /var/home, or
// /var/folders; /etc/containers stays for the host conf share. Ignition mkdirs
// only under writable /var, never at /.
func GenerateSystemDFilesForVirtiofsMounts(mounts []VirtIoFs) ([]ignition.Unit, []ignition.Directory, error) {
	unitFiles := make([]ignition.Unit, 0, len(mounts))
	dirs := make([]ignition.Directory, 0, len(mounts))
	for _, mnt := range mounts {
		mountUnit := parser.NewUnitFile()
		mountUnit.Add("Mount", "What", "%s")
		mountUnit.Add("Mount", "Where", "%s")
		mountUnit.Add("Mount", "Type", "virtiofs")
		mountOptions := fmt.Sprintf("context=\"%s\"", NFSSELinuxContext)
		if mnt.ReadOnly {
			mountOptions += ",ro"
		}
		mountUnit.Add("Mount", "Options", mountOptions)
		mountUnit.Add("Install", "WantedBy", "local-fs.target")
		mountUnitFile, err := mountUnit.ToString()
		if err != nil {
			return nil, nil, err
		}

		virtiofsMount := ignition.Unit{
			Name:     fmt.Sprintf("%s.mount", parser.PathEscape(mnt.Target)),
			Contents: new(fmt.Sprintf(mountUnitFile, mnt.Tag, mnt.Target)),
		}
		unitFiles = append(unitFiles, virtiofsMount)

		if BootcMountTargetNeedsIgnitionDir(mnt.Target) {
			dirs = append(dirs, ignition.Directory{
				Node: ignition.Node{
					Group:     ignition.GetNodeGrp("root"),
					Path:      mnt.Target,
					User:      ignition.GetNodeUsr("root"),
					Overwrite: new(true),
				},
				DirectoryEmbedded1: ignition.DirectoryEmbedded1{Mode: new(0o755)},
			})
		}
	}

	return unitFiles, dirs, nil
}
