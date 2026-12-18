package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

// DockerClient is a minimal, zero-dependency client for managing sibling containers
// labeled homecore.managed=true via the host Docker Engine API.
type DockerClient struct {
	socketPath string
	httpClient *http.Client
	available  bool
}

type SiblingContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

func NewDockerClient(socketPath string) *DockerClient {
	dc := &DockerClient{socketPath: socketPath}
	if socketPath == "" || runtime.GOOS == "windows" && strings.HasPrefix(socketPath, "/") {
		return dc
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socketPath)
		},
	}
	dc.httpClient = &http.Client{Transport: transport, Timeout: 15 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/_ping", nil)
	if resp, err := dc.httpClient.Do(req); err == nil {
		_ = resp.Body.Close()
		dc.available = resp.StatusCode == http.StatusOK
	}
	return dc
}

func (d *DockerClient) Available() bool {
	return d.available
}

func (d *DockerClient) ListManaged(ctx context.Context) ([]SiblingContainer, error) {
	if !d.available {
		return nil, nil
	}
	filters := url.QueryEscape(`{"label":["homecore.managed=true"]}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json?all=true&filters="+filters, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("docker list containers (%d): %s", resp.StatusCode, string(body))
	}
	var out []SiblingContainer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DockerClient) RestartContainer(ctx context.Context, containerID string) error {
	if !d.available {
		return fmt.Errorf("docker socket not available")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/containers/"+url.PathEscape(containerID)+"/restart", nil)
	if err != nil {
		return err
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("docker restart (%d): %s", resp.StatusCode, string(body))
	}
	return nil
}
