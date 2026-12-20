package modules

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	labelManaged          = "homecore.managed"
	labelModuleID         = "homecore.module.id"
	labelModuleVersion    = "homecore.module.version"
	labelCoreVersion      = "homecore.module.core_version"
	labelOCIVersion       = "org.opencontainers.image.version"
	labelImageCoreVersion = "homecore.core_version"
	// labelUserEnv lists the env keys an administrator set, so they can be told
	// apart from the variables an image brings along.
	labelUserEnv       = "homecore.module.env"
	defaultNetworkName = "homecore-net"
)

// DockerClient is a minimal, zero-dependency client for managing sibling containers
// labeled homecore.managed=true via the host Docker Engine API (Unix socket or TCP proxy).
type DockerClient struct {
	socketPath string
	baseURL    string
	httpClient *http.Client
	pullClient *http.Client
	available  bool
	lastErr    string
	selfID     string
}

type SiblingContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

type ContainerSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Image       string `json:"image"`
	Version     string `json:"version,omitempty"`
	CoreVersion string `json:"core_version,omitempty"`
	State       string `json:"state"` // running | exited | created | paused | restarting
	Status      string `json:"status"`
}

type ContainerSpec struct {
	ModuleID    string
	Version     string
	CoreVersion string
	Name        string
	Alias       string
	Image       string
	Env         []string
	UserEnvKeys []string
	// NoStart leaves the new container created but stopped.
	NoStart       bool
	Binds         []string
	MemoryLimitMB int
	PullAlways    bool
	Network       string
	ExtraNetworks []string
	// ValidateCoreVersion, when set, runs after pulling the target image and
	// before stopping any existing container.
	ValidateCoreVersion func(constraint string) error
}

func NewDockerClient(socketPath string) *DockerClient {
	socketPath = strings.TrimSpace(socketPath)
	dc := &DockerClient{socketPath: socketPath}
	if socketPath == "" {
		dc.lastErr = "docker socket not configured"
		return dc
	}

	var transport *http.Transport
	switch {
	case strings.HasPrefix(socketPath, "http://"), strings.HasPrefix(socketPath, "https://"):
		dc.baseURL = strings.TrimRight(socketPath, "/")
		transport = &http.Transport{
			DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		}
	case strings.HasPrefix(socketPath, "tcp://"):
		dc.baseURL = "http://" + strings.TrimRight(strings.TrimPrefix(socketPath, "tcp://"), "/")
		transport = &http.Transport{
			DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		}
	default:
		if runtime.GOOS == "windows" && strings.HasPrefix(socketPath, "/") {
			dc.lastErr = "unix docker socket unavailable on windows"
			return dc
		}
		dc.baseURL = "http://docker"
		transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socketPath)
			},
		}
	}

	dc.httpClient = &http.Client{Transport: transport, Timeout: 30 * time.Second}
	dc.pullClient = &http.Client{Transport: transport, Timeout: 10 * time.Minute}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dc.baseURL+"/_ping", nil)
	if err != nil {
		dc.lastErr = err.Error()
		return dc
	}
	resp, err := dc.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			dc.lastErr = "Docker socket permission denied — mount /var/run/docker.sock or configure a docker-socket-proxy"
		} else {
			dc.lastErr = err.Error()
		}
		return dc
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		dc.available = true
		dc.lastErr = ""
		dc.selfID, _ = os.Hostname()
	} else {
		dc.lastErr = fmt.Sprintf("docker ping returned HTTP %d", resp.StatusCode)
	}
	return dc
}

func (d *DockerClient) Available() bool {
	return d != nil && d.available
}

func (d *DockerClient) Error() string {
	if d == nil {
		return "docker client unavailable"
	}
	return d.lastErr
}

func (d *DockerClient) doJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	status, rawResp, err := d.doRaw(ctx, method, path, body, 4<<20)
	if err != nil {
		return status, err
	}
	if out != nil && len(rawResp) > 0 {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return status, err
		}
	}
	return status, nil
}

// doRaw performs one Engine API call and returns at most limit bytes of the
// response body. Error responses are turned into errors carrying Docker's message.
func (d *DockerClient) doRaw(ctx context.Context, method, path string, body any, limit int64) (int, []byte, error) {
	if !d.Available() {
		return 0, nil, fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.baseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(rawResp))
		var apiErr struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(rawResp, &apiErr) == nil && apiErr.Message != "" {
			msg = apiErr.Message
		}
		return resp.StatusCode, nil, fmt.Errorf("docker %s %s (%d): %s", method, path, resp.StatusCode, msg)
	}
	return resp.StatusCode, rawResp, nil
}

func (d *DockerClient) ListManaged(ctx context.Context) ([]SiblingContainer, error) {
	if !d.Available() {
		return nil, nil
	}
	filters := url.QueryEscape(`{"label":["homecore.managed=true"]}`)
	var out []SiblingContainer
	if _, err := d.doJSON(ctx, http.MethodGet, "/containers/json?all=true&filters="+filters, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DockerClient) FindModuleContainer(ctx context.Context, moduleID string) (*SiblingContainer, error) {
	list, err := d.ListManaged(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Labels[labelModuleID] == moduleID {
			return &list[i], nil
		}
	}
	return nil, nil
}

func cleanVersionLabel(raw string) string {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "v")
	if v == "" || v == "latest" || v == "rc" {
		return ""
	}
	return v
}

func (c *SiblingContainer) Summary() *ContainerSummary {
	if c == nil {
		return nil
	}
	name := ""
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	ver := cleanVersionLabel(c.Labels[labelOCIVersion])
	if ver == "" {
		ver = cleanVersionLabel(c.Labels[labelModuleVersion])
	}
	coreVer := strings.TrimSpace(c.Labels[labelCoreVersion])
	if coreVer == "" {
		coreVer = strings.TrimSpace(c.Labels[labelImageCoreVersion])
	}
	return &ContainerSummary{
		ID:          c.ID,
		Name:        name,
		Image:       c.Image,
		Version:     ver,
		CoreVersion: coreVer,
		State:       c.State,
		Status:      c.Status,
	}
}

type containerInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Image  string `json:"Image"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
		Env    []string          `json:"Env"`
		Tty    bool              `json:"Tty"`
	} `json:"Config"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
	NetworkSettings struct {
		Networks map[string]struct {
			Aliases []string `json:"Aliases"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (d *DockerClient) inspectContainer(ctx context.Context, idOrName string) (*containerInspect, int, error) {
	var info containerInspect
	status, err := d.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(idOrName)+"/json", nil, &info)
	if err != nil {
		return nil, status, err
	}
	return &info, status, nil
}

func (d *DockerClient) verifyManaged(ctx context.Context, containerID, expectedModuleID string) (*containerInspect, error) {
	info, _, err := d.inspectContainer(ctx, containerID)
	if err != nil {
		return nil, err
	}
	if info.Config.Labels[labelManaged] != "true" {
		return nil, fmt.Errorf("refusing to modify unmanaged container %s", containerID)
	}
	if expectedModuleID != "" && info.Config.Labels[labelModuleID] != expectedModuleID {
		return nil, fmt.Errorf("container %s does not belong to module %s", containerID, expectedModuleID)
	}
	return info, nil
}

// EnsureCoreNetwork ensures a shared internal bridge network exists for sibling modules,
// attaches Core itself with the "core" DNS alias when running inside Docker,
// and returns any additional bridge networks Core is attached to (e.g. a Postgres bridge)
// when no explicit preferred network was configured. Never attaches modules to macvlan/ipvlan VLANs.
func (d *DockerClient) EnsureCoreNetwork(ctx context.Context, preferred string) (string, []string, error) {
	explicit := strings.TrimSpace(preferred)
	primary := explicit
	if primary == "" {
		primary = defaultNetworkName
	}

	// Ensure the primary network exists.
	status, err := d.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(primary), nil, nil)
	if err != nil {
		if status != http.StatusNotFound {
			return "", nil, err
		}
		createReq := map[string]any{
			"Name":   primary,
			"Driver": "bridge",
			"Labels": map[string]string{labelManaged: "true"},
		}
		if st, cerr := d.doJSON(ctx, http.MethodPost, "/networks/create", createReq, nil); cerr != nil && st != http.StatusConflict {
			return "", nil, cerr
		}
	}

	var extraNets []string
	if d.selfID != "" {
		self, _, err := d.inspectContainer(ctx, d.selfID)
		if err == nil && self != nil {
			attachedPrimary := false
			for netName := range self.NetworkSettings.Networks {
				if netName == primary {
					attachedPrimary = true
					continue
				}
				if explicit != "" || netName == "bridge" || netName == "host" || netName == "none" {
					continue
				}
				// Only bridge networks (e.g. a separate Postgres bridge); never macvlan/ipvlan VLANs like br0.30.
				if d.networkDriver(ctx, netName) == "bridge" {
					extraNets = append(extraNets, netName)
				}
			}
			// If Core is not yet on primary (e.g., Unraid default bridge template), attach it with alias "core".
			if !attachedPrimary {
				connectReq := map[string]any{
					"Container": self.ID,
					"EndpointConfig": map[string]any{
						"Aliases": []string{"core"},
					},
				}
				if _, cerr := d.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(primary)+"/connect", connectReq, nil); cerr != nil {
					return "", nil, fmt.Errorf("connect core to %s: %w", primary, cerr)
				}
			}
		}
	}
	slices.Sort(extraNets)
	return primary, extraNets, nil
}

func (d *DockerClient) networkDriver(ctx context.Context, name string) string {
	var info struct {
		Driver string `json:"Driver"`
	}
	if _, err := d.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, &info); err != nil {
		return ""
	}
	return info.Driver
}

func (d *DockerClient) ImageExists(ctx context.Context, image string) bool {
	if !d.Available() || image == "" {
		return false
	}
	_, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(image)+"/json", nil, nil)
	return err == nil
}

func (d *DockerClient) ImageRepoDigests(ctx context.Context, imageID string) ([]string, error) {
	if !d.Available() {
		return nil, fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	if strings.TrimSpace(imageID) == "" {
		return nil, nil
	}
	var info struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if _, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(imageID)+"/json", nil, &info); err != nil {
		return nil, err
	}
	return info.RepoDigests, nil
}

func (d *DockerClient) ImageLabels(ctx context.Context, image string) (map[string]string, error) {
	if !d.Available() {
		return nil, fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	if strings.TrimSpace(image) == "" {
		return nil, nil
	}
	var info struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if _, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(image)+"/json", nil, &info); err != nil {
		return nil, err
	}
	return info.Config.Labels, nil
}

// ImageEnv returns the environment an image defines itself, as KEY=value entries.
func (d *DockerClient) ImageEnv(ctx context.Context, imageID string) ([]string, error) {
	if strings.TrimSpace(imageID) == "" {
		return nil, errors.New("image id is required")
	}
	var info struct {
		Config struct {
			Env []string `json:"Env"`
		} `json:"Config"`
	}
	if _, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(imageID)+"/json", nil, &info); err != nil {
		return nil, err
	}
	return info.Config.Env, nil
}

func (d *DockerClient) RemoteImageDigest(ctx context.Context, image string) (string, error) {
	if !d.Available() {
		return "", fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	repo, tag, err := splitImageRef(image)
	if err != nil {
		return "", err
	}
	ref := repo + ":" + tag
	if strings.HasPrefix(tag, "sha256:") {
		ref = repo + "@" + tag
	}
	parts := strings.Split(ref, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	var dist struct {
		Descriptor struct {
			Digest string `json:"digest"`
		} `json:"Descriptor"`
	}
	if _, err := d.doJSON(ctx, http.MethodGet, "/distribution/"+strings.Join(parts, "/")+"/json", nil, &dist); err != nil {
		return "", err
	}
	if strings.TrimSpace(dist.Descriptor.Digest) == "" {
		return "", fmt.Errorf("registry returned no digest for %s", image)
	}
	return strings.TrimSpace(dist.Descriptor.Digest), nil
}

func splitImageRef(image string) (repo, tag string, err error) {
	image = strings.TrimSpace(image)
	if image == "" || strings.ContainsAny(image, " \t\r\n") {
		return "", "", fmt.Errorf("invalid container image %q", image)
	}
	if strings.Contains(image, "@") {
		parts := strings.SplitN(image, "@", 2)
		return parts[0], parts[1], nil
	}
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon > lastSlash {
		return image[:lastColon], image[lastColon+1:], nil
	}
	return image, "latest", nil
}

func (d *DockerClient) PullImage(ctx context.Context, image string) error {
	if !d.Available() {
		return fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	repo, tag, err := splitImageRef(image)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("fromImage", repo)
	q.Set("tag", tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := d.pullClient.Do(req)
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("pull %s (%d): %s", image, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil {
			if evt.Error != "" {
				return fmt.Errorf("pull %s: %s", image, evt.Error)
			}
			if evt.ErrorDetail.Message != "" {
				return fmt.Errorf("pull %s: %s", image, evt.ErrorDetail.Message)
			}
		}
	}
	return scanner.Err()
}

func (d *DockerClient) CreateAndStartModule(ctx context.Context, spec ContainerSpec) (*SiblingContainer, error) {
	if !d.Available() {
		return nil, fmt.Errorf("docker engine unavailable: %s", d.Error())
	}
	if spec.ModuleID == "" || spec.Name == "" || spec.Image == "" {
		return nil, errors.New("module id, container name, and image are required")
	}

	if spec.PullAlways || !d.ImageExists(ctx, spec.Image) {
		if err := d.PullImage(ctx, spec.Image); err != nil {
			return nil, err
		}
	}

	effectiveVersion := cleanVersionLabel(spec.Version)
	effectiveCoreVersion := strings.TrimSpace(spec.CoreVersion)
	if imgLabels, err := d.ImageLabels(ctx, spec.Image); err == nil && len(imgLabels) > 0 {
		if v := cleanVersionLabel(imgLabels[labelOCIVersion]); v != "" {
			effectiveVersion = v
		}
		if cv := strings.TrimSpace(imgLabels[labelImageCoreVersion]); cv != "" {
			effectiveCoreVersion = cv
		} else if cv := strings.TrimSpace(imgLabels[labelCoreVersion]); cv != "" {
			effectiveCoreVersion = cv
		}
	}
	if spec.ValidateCoreVersion != nil && effectiveCoreVersion != "" {
		if err := spec.ValidateCoreVersion(effectiveCoreVersion); err != nil {
			return nil, err
		}
	}

	// Stop & remove any previously managed container for this module (or matching name).
	if existing, err := d.FindModuleContainer(ctx, spec.ModuleID); err == nil && existing != nil {
		_ = d.StopContainer(ctx, existing.ID, spec.ModuleID)
		if err := d.RemoveContainer(ctx, existing.ID, spec.ModuleID, false); err != nil {
			return nil, fmt.Errorf("remove previous container: %w", err)
		}
	} else if info, _, err := d.inspectContainer(ctx, spec.Name); err == nil && info != nil {
		if info.Config.Labels[labelManaged] != "true" {
			return nil, fmt.Errorf("container name %q already exists and is not managed by HomeCore", spec.Name)
		}
		_ = d.StopContainer(ctx, info.ID, "")
		if err := d.RemoveContainer(ctx, info.ID, "", false); err != nil {
			return nil, fmt.Errorf("remove previous container %s: %w", spec.Name, err)
		}
	}

	memMB := spec.MemoryLimitMB
	if memMB <= 0 {
		memMB = 256
	}
	if memMB < 64 {
		memMB = 64
	}

	primaryNet := spec.Network
	if primaryNet == "" {
		primaryNet = defaultNetworkName
	}

	hostCfg := map[string]any{
		"RestartPolicy": map[string]any{"Name": "unless-stopped"},
		"Memory":        int64(memMB) * 1024 * 1024,
		"ExtraHosts":    []string{"host.docker.internal:host-gateway"},
		"CapDrop":       []string{"ALL"},
		"SecurityOpt":   []string{"no-new-privileges:true"},
		"NetworkMode":   primaryNet,
	}
	if len(spec.Binds) > 0 {
		hostCfg["Binds"] = spec.Binds
	}

	aliases := []string{spec.Name}
	if spec.Alias != "" && spec.Alias != spec.Name {
		aliases = append(aliases, spec.Alias)
	}

	labels := map[string]string{
		labelManaged:       "true",
		labelModuleID:      spec.ModuleID,
		labelModuleVersion: effectiveVersion,
		labelUserEnv:       strings.Join(spec.UserEnvKeys, ","),
	}
	if effectiveCoreVersion != "" {
		labels[labelCoreVersion] = effectiveCoreVersion
	}

	createBody := map[string]any{
		"Image":      spec.Image,
		"Env":        spec.Env,
		"Labels":     labels,
		"HostConfig": hostCfg,
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{
				primaryNet: map[string]any{
					"Aliases": aliases,
				},
			},
		},
	}

	var created struct {
		ID string `json:"Id"`
	}
	if _, err := d.doJSON(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(spec.Name), createBody, &created); err != nil {
		return nil, err
	}

	for _, extra := range spec.ExtraNetworks {
		if extra == "" || extra == primaryNet {
			continue
		}
		connectReq := map[string]any{
			"Container": created.ID,
			"EndpointConfig": map[string]any{
				"Aliases": aliases,
			},
		}
		if _, err := d.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(extra)+"/connect", connectReq, nil); err != nil {
			_ = d.RemoveContainer(ctx, created.ID, spec.ModuleID, false)
			return nil, fmt.Errorf("attach extra network %s: %w", extra, err)
		}
	}

	if !spec.NoStart {
		if err := d.StartContainer(ctx, created.ID, spec.ModuleID); err != nil {
			return nil, err
		}
	}
	return d.FindModuleContainer(ctx, spec.ModuleID)
}

func (d *DockerClient) StartContainer(ctx context.Context, containerID, expectedModuleID string) error {
	if _, err := d.verifyManaged(ctx, containerID, expectedModuleID); err != nil {
		return err
	}
	status, err := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerID)+"/start", nil, nil)
	if err != nil && status != http.StatusNotModified {
		return err
	}
	return nil
}

func (d *DockerClient) StopContainer(ctx context.Context, containerID, expectedModuleID string) error {
	if _, err := d.verifyManaged(ctx, containerID, expectedModuleID); err != nil {
		return err
	}
	status, err := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerID)+"/stop?t=10", nil, nil)
	if err != nil && status != http.StatusNotModified {
		return err
	}
	return nil
}

func (d *DockerClient) RestartContainer(ctx context.Context, containerID string) error {
	if _, err := d.verifyManaged(ctx, containerID, ""); err != nil {
		return err
	}
	_, err := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerID)+"/restart?t=10", nil, nil)
	return err
}

func (d *DockerClient) RemoveContainer(ctx context.Context, containerID, expectedModuleID string, removeVolumes bool) error {
	if _, err := d.verifyManaged(ctx, containerID, expectedModuleID); err != nil {
		return err
	}
	q := "?force=true"
	if removeVolumes {
		q += "&v=true"
	}
	status, err := d.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(containerID)+q, nil, nil)
	if err != nil && status != http.StatusNotFound {
		return err
	}
	return nil
}
