// Package storageui serves the U-10 screens that every resource shares: the
// persistent storage page of an application or a standalone database, the
// maintenance page of an application or a service, and the container file
// browser. The PHP sources are App\Livewire\Project\Service\Storage,
// App\Livewire\Project\Shared\Storages\All, App\Livewire\Project\Shared\Maintenance
// and App\Livewire\Project\Shared\FileBrowser.
package storageui

// U10Project is the project identity of the page breadcrumb.
type U10Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U10Environment is the environment identity of the page breadcrumb.
type U10Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U10Resource is the application, database, or service that owns the storage.
type U10Resource struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	StatusType string `json:"statusType"`
	ServerName string `json:"serverName"`
	TypeLabel  string `json:"typeLabel"`
	// Type is the database type (standalone-postgresql, ...); empty otherwise.
	Type string `json:"type,omitempty"`
}

// U10Volume is one named Docker volume of a resource.
type U10Volume struct {
	UUID             string   `json:"uuid"`
	Name             string   `json:"name"`
	MountPath        string   `json:"mountPath"`
	PreviewSuffix    bool     `json:"previewSuffix"`
	ReadOnly         bool     `json:"readOnly"`
	Shared           bool     `json:"shared"`
	UsedByContainers []string `json:"usedByContainers"`
}

// U10FileMount is one file or directory that Coolify writes next to a resource.
type U10FileMount struct {
	UUID            string `json:"uuid"`
	FsPath          string `json:"fsPath"`
	MountPath       string `json:"mountPath"`
	Content         string `json:"content"`
	ContentTooLarge bool   `json:"contentTooLarge"`
	IsDirectory     bool   `json:"isDirectory"`
	IsHostFile      bool   `json:"isHostFile"`
	ReadOnly        bool   `json:"readOnly"`
}

// U10StoragesProps is the page of the persistent storage screen.
type U10StoragesProps struct {
	Project                 U10Project     `json:"project"`
	Environment             U10Environment `json:"environment"`
	Resource                U10Resource    `json:"resource"`
	CanUpdate               bool           `json:"canUpdate"`
	IsCompose               bool           `json:"isCompose"`
	SupportsPreviewSuffix   bool           `json:"supportsPreviewSuffix"`
	VolumeUnavailableReason string         `json:"volumeUnavailableReason"`
	DefaultVolumeName       string         `json:"defaultVolumeName"`
	DefaultDirectorySource  string         `json:"defaultDirectorySource"`
	Volumes                 []U10Volume    `json:"volumes"`
	Files                   []U10FileMount `json:"files"`
	Directories             []U10FileMount `json:"directories"`
}
