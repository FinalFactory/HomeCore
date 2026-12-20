package modules

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

type fakeDocker struct {
	mu         sync.Mutex
	networks   map[string]string // network -> driver
	connected  map[string][]string // network -> container IDs
	pulled     []string
	containers map[string]*fakeContainer
	nextID     int
	// imageEnv maps an image reference to the environment the image defines.
	imageEnv map[string][]string
	// logQueries records the query string of every log request.
	logQueries []string
}

// fakeLogLine is one line a container wrote to stdout (1) or stderr (2).
type fakeLogLine struct {
	Stream byte
	Text   string
}

// fakeImageID is the content id the fake engine reports for an image reference.
func fakeImageID(ref string) string { return "sha256:" + ref }

type fakeContainer struct {
	ID         string
	Name       string
	Image      string
	Env        []string
	Labels     map[string]string
	Binds      []string
	CapDrop    []string
	SecOpt     []string
	Memory     int64
	State      string
	Networks   map[string][]string
	Tty        bool
	Logs       []fakeLogLine
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		networks:  map[string]string{"proxynet": "bridge", "br0.30": "macvlan"},
		connected: map[string][]string{},
		containers: map[string]*fakeContainer{
			"core-self": {
				ID:       "core-self",
				Name:     "/HomeCore",
				Labels:   map[string]string{},
				State:    "running",
				Networks: map[string][]string{"proxynet": {"HomeCore"}, "br0.30": {}},
			},
			"unmanaged-1": {
				ID:     "unmanaged-1",
				Name:   "/frigate",
				Labels: map[string]string{"app": "frigate"},
				State:  "running",
			},
		},
	}
}

func (f *fakeDocker) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		p := r.URL.Path

		switch {
		case r.Method == http.MethodGet && p == "/_ping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
			return

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/networks/"):
			name := strings.TrimPrefix(p, "/networks/")
			if drv, ok := f.networks[name]; ok {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"Name":"` + name + `","Driver":"` + drv + `"}`))
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
			return

		case r.Method == http.MethodPost && p == "/networks/create":
			var req struct{ Name, Driver string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Driver == "" {
				req.Driver = "bridge"
			}
			f.networks[req.Name] = req.Driver
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"net-1"}`))
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/networks/") && strings.HasSuffix(p, "/connect"):
			netName := strings.TrimSuffix(strings.TrimPrefix(p, "/networks/"), "/connect")
			var req struct {
				Container      string
				EndpointConfig struct{ Aliases []string }
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.connected[netName] = append(f.connected[netName], req.Container)
			if c := f.containers[req.Container]; c != nil {
				if c.Networks == nil {
					c.Networks = map[string][]string{}
				}
				c.Networks[netName] = req.EndpointConfig.Aliases
			}
			w.WriteHeader(http.StatusOK)
			return

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json"):
			ref := strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json"), "sha256:")
			if !slices.Contains(f.pulled, ref) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":     fakeImageID(ref),
				"Config": map[string]any{"Env": f.imageEnv[ref]},
			})
			return

		case r.Method == http.MethodPost && p == "/images/create":
			img := r.URL.Query().Get("fromImage") + ":" + r.URL.Query().Get("tag")
			f.pulled = append(f.pulled, img)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
			return

		case r.Method == http.MethodGet && p == "/containers/json":
			out := make([]SiblingContainer, 0)
			for _, c := range f.containers {
				if c.Labels[labelManaged] != "true" {
					continue
				}
				out = append(out, SiblingContainer{
					ID:     c.ID,
					Names:  []string{"/" + strings.TrimPrefix(c.Name, "/")},
					Image:  c.Image,
					State:  c.State,
					Status: c.State,
					Labels: c.Labels,
				})
			}
			_ = json.NewEncoder(w).Encode(out)
			return

		case r.Method == http.MethodPost && p == "/containers/create":
			var body struct {
				Image      string            `json:"Image"`
				Env        []string          `json:"Env"`
				Labels     map[string]string `json:"Labels"`
				HostConfig struct {
					Memory      int64    `json:"Memory"`
					Binds       []string `json:"Binds"`
					CapDrop     []string `json:"CapDrop"`
					SecurityOpt []string `json:"SecurityOpt"`
					NetworkMode string   `json:"NetworkMode"`
				} `json:"HostConfig"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextID++
			id := "mod-c-" + string(rune('0'+f.nextID))
			f.containers[id] = &fakeContainer{
				ID:       id,
				Name:     "/" + r.URL.Query().Get("name"),
				Image:    body.Image,
				Env:      body.Env,
				Labels:   body.Labels,
				Binds:    body.HostConfig.Binds,
				CapDrop:  body.HostConfig.CapDrop,
				SecOpt:   body.HostConfig.SecurityOpt,
				Memory:   body.HostConfig.Memory,
				State:    "created",
				Networks: map[string][]string{body.HostConfig.NetworkMode: {}},
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
			return

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/containers/") && strings.HasSuffix(p, "/json"):
			key := strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/json")
			c := f.findByIDOrName(key)
			if c == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			nets := map[string]any{}
			for n, al := range c.Networks {
				nets[n] = map[string]any{"Aliases": al}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":    c.ID,
				"Name":  c.Name,
				"Image": fakeImageID(c.Image),
				"Config": map[string]any{
					"Image":  c.Image,
					"Labels": c.Labels,
					"Env":    c.Env,
					"Tty":    c.Tty,
				},
				"State":           map[string]any{"Running": c.State == "running"},
				"NetworkSettings": map[string]any{"Networks": nets},
			})
			return

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/containers/") && strings.HasSuffix(p, "/logs"):
			c := f.findByIDOrName(strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/logs"))
			if c == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.logQueries = append(f.logQueries, r.URL.RawQuery)
			lines := c.Logs
			if n, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && n < len(lines) {
				lines = lines[len(lines)-n:]
			}
			for _, line := range lines {
				if !c.Tty {
					// The engine prefixes each chunk with [stream, 0, 0, 0, size].
					header := make([]byte, 8)
					header[0] = line.Stream
					binary.BigEndian.PutUint32(header[4:], uint32(len(line.Text)))
					_, _ = w.Write(header)
				}
				_, _ = w.Write([]byte(line.Text))
			}
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/containers/"):
			rest := strings.TrimPrefix(p, "/containers/")
			parts := strings.Split(rest, "/")
			if len(parts) != 2 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			c := f.findByIDOrName(parts[0])
			if c == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			switch parts[1] {
			case "start", "restart":
				c.State = "running"
				w.WriteHeader(http.StatusNoContent)
			case "stop":
				c.State = "exited"
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return

		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/containers/"):
			id := strings.TrimPrefix(p, "/containers/")
			if c := f.findByIDOrName(id); c != nil {
				delete(f.containers, c.ID)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

func (f *fakeDocker) findByIDOrName(key string) *fakeContainer {
	if c, ok := f.containers[key]; ok {
		return c
	}
	for _, c := range f.containers {
		if strings.TrimPrefix(c.Name, "/") == key {
			return c
		}
	}
	return nil
}

func TestSiblingModuleLifecycleAndSecurity(t *testing.T) {
	fd := newFakeDocker()
	srv := httptest.NewServer(fd.handler())
	defer srv.Close()

	mgr := NewManager(nil, nil, srv.URL)
	if !mgr.DockerAvailable() {
		t.Fatalf("expected docker available, got err: %s", mgr.DockerError())
	}
	mgr.docker.selfID = "core-self"
	mgr.SetRuntimeOptions(RuntimeOptions{
		DatabaseURL:        "postgres://homecore:pw@postgres:5432/homecore",
		MasterKeyHex:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		InternalSecret:     "internal-secret-123",
		ModuleRegistry:     "git.finalfactory.de/finalfactory",
		ModuleTag:          "v0.1.0-rc.2",
		DefaultOllamaURL:   "http://192.168.1.10:11434",
		DefaultOllamaModel: "qwen3.5:4b",
	})

	// Seed mail, llm-sorter, and a third-party module into cache
	mgr.cache["core.mail"] = &ModuleRecord{
		ID:      "core.mail",
		Name:    "Mail Hub",
		Version: "0.1.0",
		Status:  "available",
		Manifest: sdk.Manifest{
			ID:      "core.mail",
			Name:    "Mail Hub",
			Version: "0.1.0",
			Runtime: sdk.RuntimeConfig{
				Type:      "container",
				Image:     "ghcr.io/finalfactory/homecore-mail:v0.1.0-rc.2",
				Port:      8081,
				Resources: sdk.ResourceConfig{MemoryLimitMB: 128},
			},
			Dependencies: sdk.DependencyConfig{Database: true, BlobStore: true},
			Permissions:  sdk.Permissions{Events: sdk.EventPermissions{Publish: []string{"mail.received"}}},
		},
	}
	mgr.cache["core.llm-sorter"] = &ModuleRecord{
		ID:      "core.llm-sorter",
		Name:    "Mail Sorter",
		Version: "0.1.0",
		Status:  "active",
		Manifest: sdk.Manifest{
			ID:      "core.llm-sorter",
			Name:    "Mail Sorter",
			Version: "0.1.0",
			Runtime: sdk.RuntimeConfig{
				Type:  "container",
				Image: "ghcr.io/finalfactory/homecore-llm-sorter:v0.1.0-rc.2",
				Port:  8083,
			},
			Dependencies: sdk.DependencyConfig{Database: true},
			Permissions:  sdk.Permissions{Events: sdk.EventPermissions{Subscribe: []string{"mail.received"}}},
		},
	}
	mgr.cache["community.notes"] = &ModuleRecord{
		ID:      "community.notes",
		Name:    "Notes",
		Version: "1.0.0",
		Status:  "pending_approval",
		Manifest: sdk.Manifest{
			ID:      "community.notes",
			Name:    "Notes",
			Version: "1.0.0",
			Runtime: sdk.RuntimeConfig{
				Type:  "container",
				Image: "ghcr.io/example/notes:1.0.0",
				Port:  8090,
			},
		},
	}

	// 1. Refuse touching unmanaged container (e.g. Frigate)
	if err := mgr.docker.StopContainer(t.Context(), "unmanaged-1", ""); err == nil {
		t.Fatal("expected error stopping unmanaged container")
	}

	// 2. Install core.mail — verify registry rewrite, core network attach, extra proxynet, master key, and security opts
	if _, err := mgr.InstallModule(t.Context(), "core.mail", InstallOptions{Image: "invalid image"}); err == nil || mgr.Get("core.mail").Status != "available" {
		t.Fatal("failed install changed catalog status")
	}
	rec, err := mgr.InstallModule(t.Context(), "core.mail", InstallOptions{})
	if err != nil {
		t.Fatalf("install core.mail: %v", err)
	}
	if rec.Container == nil || rec.Container.State != "running" {
		t.Fatalf("expected running container, got %+v", rec.Container)
	}
	if rec.Endpoint != "http://mail:8081" {
		t.Fatalf("expected endpoint http://mail:8081, got %s", rec.Endpoint)
	}
	if !slices.Contains(fd.pulled, "git.finalfactory.de/finalfactory/homecore-mail:v0.1.0-rc.2") {
		t.Fatalf("expected rewritten image pull, got %v", fd.pulled)
	}
	if !slices.Contains(fd.connected["homecore-net"], "core-self") {
		t.Fatalf("expected core-self connected to homecore-net, got %v", fd.connected)
	}
	mailC := fd.containers[rec.Container.ID]
	if !slices.Contains(mailC.CapDrop, "ALL") || !slices.Contains(mailC.SecOpt, "no-new-privileges:true") {
		t.Fatalf("missing security hardening on module container: %+v", mailC)
	}
	if !slices.Contains(fd.connected["proxynet"], mailC.ID) {
		t.Fatalf("expected mail container connected to extra bridge network proxynet")
	}
	if slices.Contains(fd.connected["br0.30"], mailC.ID) {
		t.Fatalf("sibling module must NEVER be attached to macvlan VLAN br0.30")
	}
	// Explicit HOMECORE_DOCKER_NETWORK should keep modules strictly on that single network.
	primaryOnly, extras, err := mgr.docker.EnsureCoreNetwork(t.Context(), "homecore-net")
	if err != nil || primaryOnly != "homecore-net" || len(extras) != 0 {
		t.Fatalf("explicit network must not attach extras: primary=%q extras=%v err=%v", primaryOnly, extras, err)
	}
	hasMaster := slices.ContainsFunc(mailC.Env, func(s string) bool { return strings.HasPrefix(s, "HOMECORE_MASTER_KEY=") })
	hasInternal := slices.ContainsFunc(mailC.Env, func(s string) bool { return strings.HasPrefix(s, "HOMECORE_INTERNAL_SECRET=") })
	if !hasMaster || hasInternal {
		t.Fatalf("unexpected secret env on core.mail: master=%v internal=%v", hasMaster, hasInternal)
	}

	// 3. Reject reserved env override on Install
	if _, err := mgr.InstallModule(t.Context(), "core.llm-sorter", InstallOptions{
		Env: map[string]string{"DATABASE_URL": "postgres://evil"},
	}); err == nil {
		t.Fatal("expected rejection of reserved DATABASE_URL override")
	}

	// 4. Install llm-sorter with custom OLLAMA_URL, then UpdateModule and verify OLLAMA_URL is preserved
	llmRec, err := mgr.InstallModule(t.Context(), "core.llm-sorter", InstallOptions{
		Env: map[string]string{"OLLAMA_URL": "http://10.0.0.5:11434"},
	})
	if err != nil {
		t.Fatalf("install llm-sorter: %v", err)
	}
	updated, err := mgr.UpdateModule(t.Context(), "core.llm-sorter", "")
	if err != nil {
		t.Fatalf("update llm-sorter: %v", err)
	}
	llmC := fd.containers[updated.Container.ID]
	if !slices.Contains(llmC.Env, "OLLAMA_URL=http://10.0.0.5:11434") {
		t.Fatalf("expected OLLAMA_URL preserved after update, got %v", llmC.Env)
	}
	if llmRec.Container.ID == updated.Container.ID {
		t.Fatalf("expected container recreated on update")
	}

	// 5. Third-party module must NEVER get master key, internal secret, or database url (database=false)
	notesRec, err := mgr.InstallModule(t.Context(), "community.notes", InstallOptions{})
	if err != nil {
		t.Fatalf("install community.notes: %v", err)
	}
	notesC := fd.containers[notesRec.Container.ID]
	for _, forbidden := range []string{"HOMECORE_MASTER_KEY=", "HOMECORE_INTERNAL_SECRET=", "DATABASE_URL="} {
		if slices.ContainsFunc(notesC.Env, func(s string) bool { return strings.HasPrefix(s, forbidden) }) {
			t.Fatalf("third-party module received forbidden env %s: %v", forbidden, notesC.Env)
		}
	}

	// 6. Stop -> Start -> Restart -> Uninstall
	stopped, err := mgr.StopModule(t.Context(), "core.mail")
	if err != nil || stopped.Status != "disabled" || stopped.Container.State != "exited" {
		t.Fatalf("stop failed: rec=%+v err=%v", stopped, err)
	}
	started, err := mgr.StartModule(t.Context(), "core.mail")
	if err != nil || started.Status != "active" || started.Container.State != "running" {
		t.Fatalf("start failed: rec=%+v err=%v", started, err)
	}
	if _, err := mgr.RestartModule(t.Context(), "core.mail"); err != nil {
		t.Fatalf("restart failed: %v", err)
	}
	uninstalled, err := mgr.UninstallModule(t.Context(), "core.mail", false)
	if err != nil || uninstalled.Status != "available" || uninstalled.Container != nil {
		t.Fatalf("uninstall failed: rec=%+v err=%v", uninstalled, err)
	}
}
