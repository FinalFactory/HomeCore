package sdk

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
)

var (
	moduleIDPattern = regexp.MustCompile(`^[a-z0-9]+\.[a-z0-9-]+$`)
	semverPattern   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$`)
)

// Manifest defines the HomeCore module contract loaded from module.yaml.
type Manifest struct {
	ID           string           `yaml:"id" json:"id"`
	Name         string           `yaml:"name" json:"name"`
	Version      string           `yaml:"version" json:"version"`
	Description  string           `yaml:"description,omitempty" json:"description,omitempty"`
	Runtime      RuntimeConfig    `yaml:"runtime" json:"runtime"`
	Dependencies DependencyConfig `yaml:"dependencies,omitempty" json:"dependencies,omitempty"`
	Permissions  Permissions      `yaml:"permissions" json:"permissions"`
	Search       SearchConfig     `yaml:"search,omitempty" json:"search,omitempty"`
	UI           UIConfig         `yaml:"ui,omitempty" json:"ui,omitempty"`
}

type RuntimeConfig struct {
	Type       string         `yaml:"type" json:"type"` // container | external
	Image      string         `yaml:"image,omitempty" json:"image,omitempty"`
	Endpoint   string         `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Port       int            `yaml:"port" json:"port"`
	HealthPath string         `yaml:"health_path" json:"health_path"`
	Resources  ResourceConfig `yaml:"resources,omitempty" json:"resources,omitempty"`
}

type ResourceConfig struct {
	MemoryLimitMB int  `yaml:"memory_limit_mb,omitempty" json:"memory_limit_mb,omitempty"`
	GPU           bool `yaml:"gpu,omitempty" json:"gpu,omitempty"`
}

type DependencyConfig struct {
	CoreVersion string             `yaml:"core_version,omitempty" json:"core_version,omitempty"`
	Modules     []ModuleDependency `yaml:"modules,omitempty" json:"modules,omitempty"`
	Database    bool               `yaml:"database,omitempty" json:"database,omitempty"`
	BlobStore   bool               `yaml:"blob_store,omitempty" json:"blob_store,omitempty"`
}

type ModuleDependency struct {
	ID      string `yaml:"id" json:"id"`
	Version string `yaml:"version,omitempty" json:"version,omitempty"`
}

type Permissions struct {
	API     []string           `yaml:"api,omitempty" json:"api,omitempty"`
	Events  EventPermissions   `yaml:"events,omitempty" json:"events,omitempty"`
	Network NetworkPermissions `yaml:"network,omitempty" json:"network,omitempty"`
	Secrets []string           `yaml:"secrets,omitempty" json:"secrets,omitempty"`
}

type EventPermissions struct {
	Subscribe []string `yaml:"subscribe,omitempty" json:"subscribe,omitempty"`
	Publish   []string `yaml:"publish,omitempty" json:"publish,omitempty"`
}

type NetworkPermissions struct {
	Egress []EgressRule `yaml:"egress,omitempty" json:"egress,omitempty"`
}

type EgressRule struct {
	Description      string `yaml:"description" json:"description"`
	Ports            []int  `yaml:"ports,omitempty" json:"ports,omitempty"`
	ConfigurableHost bool   `yaml:"configurable_host,omitempty" json:"configurable_host,omitempty"`
}

type SearchConfig struct {
	Enabled  bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
}

type WidgetConfig struct {
	Enabled  bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Title    string `yaml:"title,omitempty" json:"title,omitempty"`
}

type UIConfig struct {
	SettingsPath string        `yaml:"settings_path,omitempty" json:"settings_path,omitempty"`
	Widget       *WidgetConfig `yaml:"widget,omitempty" json:"widget,omitempty"`
	NavItems     []NavItem     `yaml:"nav_items,omitempty" json:"nav_items,omitempty"`
}

type NavItem struct {
	Label      string `yaml:"label" json:"label"`
	Icon       string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Path       string `yaml:"path" json:"path"`
	MobileMode string `yaml:"mobile_mode,omitempty" json:"mobile_mode,omitempty"` // native | webview
}

// PermissionDiff captures newly requested permissions when upgrading a module.
type PermissionDiff struct {
	AddedAPI       []string     `json:"added_api,omitempty"`
	AddedSubscribe []string     `json:"added_subscribe,omitempty"`
	AddedPublish   []string     `json:"added_publish,omitempty"`
	AddedSecrets   []string     `json:"added_secrets,omitempty"`
	AddedEgress    []EgressRule `json:"added_egress,omitempty"`
}

func (d PermissionDiff) RequiresApproval() bool {
	return len(d.AddedAPI) > 0 ||
		len(d.AddedSubscribe) > 0 ||
		len(d.AddedPublish) > 0 ||
		len(d.AddedSecrets) > 0 ||
		len(d.AddedEgress) > 0
}

func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}
	return ParseManifest(data)
}

func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest yaml: %w", err)
	}
	if widget := m.UI.Widget; widget != nil && widget.Endpoint == "" {
		widget.Endpoint = "/widget"
	}
	if m.Runtime.HealthPath == "" {
		m.Runtime.HealthPath = "/healthz"
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *Manifest) Validate() error {
	if !moduleIDPattern.MatchString(m.ID) {
		return fmt.Errorf("invalid module id %q: must match <namespace>.<name>", m.ID)
	}
	if len(m.Name) < 2 || len(m.Name) > 80 {
		return errors.New("module name must be between 2 and 80 characters")
	}
	if !semverPattern.MatchString(m.Version) {
		return fmt.Errorf("invalid semver version %q", m.Version)
	}
	if err := ValidateCoreVersionConstraint(m.Dependencies.CoreVersion); err != nil {
		return err
	}
	switch m.Runtime.Type {
	case "container":
		if m.Runtime.Image == "" {
			return errors.New("container runtime requires runtime.image")
		}
	case "external":
		if m.Runtime.Endpoint == "" {
			return errors.New("external runtime requires runtime.endpoint")
		}
	default:
		return fmt.Errorf("invalid runtime.type %q: expected container or external", m.Runtime.Type)
	}
	if m.Runtime.Port < 1 || m.Runtime.Port > 65535 {
		return fmt.Errorf("invalid runtime.port %d", m.Runtime.Port)
	}
	for _, eg := range m.Permissions.Network.Egress {
		if eg.Description == "" {
			return errors.New("every network egress rule must include a description")
		}
	}
	for _, nav := range m.UI.NavItems {
		if nav.Label == "" || nav.Path == "" {
			return errors.New("ui nav_items must define label and path")
		}
		if nav.MobileMode != "" && nav.MobileMode != "native" && nav.MobileMode != "webview" {
			return fmt.Errorf("invalid mobile_mode %q", nav.MobileMode)
		}
	}
	return nil
}

// DiffPermissions returns permissions present in next that were not approved in prev.
func DiffPermissions(prev, next Permissions) PermissionDiff {
	var diff PermissionDiff
	for _, p := range next.API {
		if !slices.Contains(prev.API, p) {
			diff.AddedAPI = append(diff.AddedAPI, p)
		}
	}
	for _, s := range next.Events.Subscribe {
		if !slices.Contains(prev.Events.Subscribe, s) {
			diff.AddedSubscribe = append(diff.AddedSubscribe, s)
		}
	}
	for _, p := range next.Events.Publish {
		if !slices.Contains(prev.Events.Publish, p) {
			diff.AddedPublish = append(diff.AddedPublish, p)
		}
	}
	for _, sec := range next.Secrets {
		if !slices.Contains(prev.Secrets, sec) {
			diff.AddedSecrets = append(diff.AddedSecrets, sec)
		}
	}
	for _, eg := range next.Network.Egress {
		matched := false
		for _, oldEg := range prev.Network.Egress {
			if oldEg.Description == eg.Description && slices.Equal(oldEg.Ports, eg.Ports) {
				matched = true
				break
			}
		}
		if !matched {
			diff.AddedEgress = append(diff.AddedEgress, eg)
		}
	}
	return diff
}
