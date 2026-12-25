package pods

// CreateOptions are optional options for creating pods
//
//go:generate go run ../generator/generator.go CreateOptions
type CreateOptions struct{}

// InspectOptions are optional options for inspecting pods
//
//go:generate go run ../generator/generator.go InspectOptions
type InspectOptions struct{}

// KillOptions are optional options for killing pods
//
//go:generate go run ../generator/generator.go KillOptions
type KillOptions struct {
	Signal *string
}

// PauseOptions are optional options for pausing pods
//
//go:generate go run ../generator/generator.go PauseOptions
type PauseOptions struct{}

// PruneOptions are optional options for pruning pods
//
//go:generate go run ../generator/generator.go PruneOptions
type PruneOptions struct{}

// ListOptions are optional options for listing pods
//
//go:generate go run ../generator/generator.go ListOptions
type ListOptions struct {
	Filters map[string][]string
}

// RestartOptions are optional options for restarting pods
//
//go:generate go run ../generator/generator.go RestartOptions
type RestartOptions struct{}

// StartOptions are optional options for starting pods
//
//go:generate go run ../generator/generator.go StartOptions
type StartOptions struct{}

// StopOptions are optional options for stopping pods
//
//go:generate go run ../generator/generator.go StopOptions
type StopOptions struct {
	Timeout *int
}

// TopOptions are optional options for getting top on pods
//
//go:generate go run ../generator/generator.go TopOptions
type TopOptions struct {
	Descriptors []string
}

// UnpauseOptions are optional options for unpausinging pods
//
//go:generate go run ../generator/generator.go UnpauseOptions
type UnpauseOptions struct{}

// StatsOptions are optional options for getting stats of pods
//
//go:generate go run ../generator/generator.go StatsOptions
type StatsOptions struct {
	All *bool
}

// RemoveOptions are optional options for removing pods
//
//go:generate go run ../generator/generator.go RemoveOptions
type RemoveOptions struct {
	Force   *bool
	Timeout *uint
}

// ExistsOptions are optional options for checking if a pod exists
//
//go:generate go run ../generator/generator.go ExistsOptions
type ExistsOptions struct{}

// CloneOptions are the options to override when cloning a pod.
// Unset fields keep the value of the original pod.
//
// swagger:model PodCloneEntities
//
//go:generate go run ../generator/generator.go CloneOptions
type CloneOptions struct {
	// Name of the new pod
	Name *string `json:"name,omitempty"`
	// Start starts the new pod
	Start *bool `json:"start,omitempty"`
	// Destroy removes the original pod after cloning it
	Destroy *bool `json:"destroy,omitempty"`

	// Options for the infra container of the new pod
	BlkIOWeight        *string           `json:"blkio_weight,omitempty"`
	BlkIOWeightDevice  []string          `json:"blkio_weight_device,omitempty"`
	CgroupParent       *string           `json:"cgroup_parent,omitempty"`
	CPUShares          *uint64           `json:"cpu_shares,omitempty"`
	CPUs               *float64          `json:"cpus,omitempty"`
	CPUSetCPUs         *string           `json:"cpuset_cpus,omitempty"`
	CPUSetMems         *string           `json:"cpuset_mems,omitempty"`
	Devices            []string          `json:"devices,omitempty"`
	DeviceReadBPs      []string          `json:"device_read_bps,omitempty"`
	DeviceWriteBPs     []string          `json:"device_write_bps,omitempty"`
	GIDMap             []string          `json:"gidmap,omitempty"`
	GPUs               []string          `json:"gpus,omitempty"`
	Hostname           *string           `json:"hostname,omitempty"`
	InfraCommand       *string           `json:"infra_command,omitempty"`
	InfraConmonPidFile *string           `json:"infra_conmon_pidfile,omitempty"`
	InfraName          *string           `json:"infra_name,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
	Memory             *string           `json:"memory,omitempty"`
	MemorySwap         *string           `json:"memory_swap,omitempty"`
	PID                *string           `json:"pid,omitempty"`
	Restart            *string           `json:"restart,omitempty"`
	SecurityOpt        []string          `json:"security_opt,omitempty"`
	ShmSize            *string           `json:"shm_size,omitempty"`
	ShmSizeSystemd     *string           `json:"shm_size_systemd,omitempty"`
	SubGIDName         *string           `json:"subgidname,omitempty"`
	SubUIDName         *string           `json:"subuidname,omitempty"`
	Sysctl             []string          `json:"sysctl,omitempty"`
	UIDMap             []string          `json:"uidmap,omitempty"`
	UserNS             *string           `json:"userns,omitempty"`
	UTS                *string           `json:"uts,omitempty"`
	Volume             []string          `json:"volume,omitempty"`
	VolumesFrom        []string          `json:"volumes_from,omitempty"`
}
