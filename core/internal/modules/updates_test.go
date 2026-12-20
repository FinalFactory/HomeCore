package modules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func TestCheckModuleUpdatesAndUpdateAll(t *testing.T) {
	f := newFakeDocker()
	f.containers["c-mail"] = &fakeContainer{
		ID:     "c-mail",
		Name:   "/homecore-mod-mail",
		Image:  "ghcr.io/finalfactory/homecore-mail:v0.1.0-rc.5",
		State:  "running",
		Labels: map[string]string{labelManaged: "true", labelModuleID: "core.mail"},
	}
	f.containers["c-cal"] = &fakeContainer{
		ID:     "c-cal",
		Name:   "/homecore-mod-calendar",
		Image:  "ghcr.io/finalfactory/homecore-calendar:latest",
		State:  "running",
		Labels: map[string]string{labelManaged: "true", labelModuleID: "core.calendar"},
	}
	f.containers["c-ts"] = &fakeContainer{
		ID:     "c-ts",
		Name:   "/homecore-mod-tailscale",
		Image:  "ghcr.io/finalfactory/homecore-tailscale:latest",
		State:  "running",
		Labels: map[string]string{labelManaged: "true", labelModuleID: "core.tailscale"},
	}

	imageDigests := map[string][]string{
		"sha256:mail-old": {"ghcr.io/finalfactory/homecore-mail@sha256:1111"},
		"sha256:cal-old":  {"ghcr.io/finalfactory/homecore-calendar@sha256:2222"},
		"sha256:ts-same":  {"ghcr.io/finalfactory/homecore-tailscale@sha256:3333"},
	}
	remoteDigests := map[string]string{
		"ghcr.io/finalfactory/homecore-mail:v0.1.0-rc.6":  "sha256:1111new",
		"ghcr.io/finalfactory/homecore-calendar:latest":   "sha256:2222new",
		"ghcr.io/finalfactory/homecore-tailscale:latest":  "sha256:3333",
	}

	baseHandler := f.handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// Container inspect returns local image SHA + configured image tag.
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/containers/") && strings.HasSuffix(p, "/json") {
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/json")
			if c := f.containers[id]; c != nil {
				imgSHA := "sha256:mail-old"
				if id == "c-cal" {
					imgSHA = "sha256:cal-old"
				} else if id == "c-ts" {
					imgSHA = "sha256:ts-same"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Id":    c.ID,
					"Name":  c.Name,
					"Image": imgSHA,
					"Config": map[string]any{
						"Image":  c.Image,
						"Labels": c.Labels,
						"Env":    c.Env,
					},
				})
				return
			}
		}
		// Local image inspect returns RepoDigests.
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json") {
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")
			if digests, ok := imageDigests[id]; ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"RepoDigests": digests})
				return
			}
		}
		// Remote distribution manifest digest check.
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/distribution/") && strings.HasSuffix(p, "/json") {
			ref := strings.TrimSuffix(strings.TrimPrefix(p, "/distribution/"), "/json")
			if digest, ok := remoteDigests[ref]; ok {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Descriptor": map[string]any{"digest": digest},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	mgr := NewManager(nil, nil, srv.URL)
	mgr.cache = map[string]*ModuleRecord{
			"core.mail": {
				ID:     "core.mail",
				Name:   "Mail Hub",
				Status: "active",
				Manifest: sdk.Manifest{
					ID:      "core.mail",
					Name:    "Mail Hub",
					Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-mail:v0.1.0-rc.6", Port: 8081},
				},
			},
			"core.calendar": {
				ID:     "core.calendar",
				Name:   "Calendar",
				Status: "active",
				Manifest: sdk.Manifest{
					ID:      "core.calendar",
					Name:    "Calendar",
					Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-calendar:latest", Port: 8082},
				},
			},
			"core.tailscale": {
				ID:     "core.tailscale",
				Name:   "Tailscale",
				Status: "active",
				Manifest: sdk.Manifest{
					ID:      "core.tailscale",
					Name:    "Tailscale",
					Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-tailscale:latest", Port: 8084},
				},
			},
		}

	report, err := mgr.CheckModuleUpdates(context.Background())
	if err != nil {
		t.Fatalf("CheckModuleUpdates: %v", err)
	}
	if report.UpdatesAvailable != 2 || len(report.Results) != 3 {
		t.Fatalf("expected 2 updates out of 3 modules, got %+v", report)
	}

	byID := map[string]ModuleUpdateStatus{}
	for _, r := range report.Results {
		byID[r.ModuleID] = r
	}
	if !byID["core.mail"].UpdateAvailable {
		t.Fatalf("expected core.mail update available (tag changed): %+v", byID["core.mail"])
	}
	if !byID["core.calendar"].UpdateAvailable {
		t.Fatalf("expected core.calendar update available (digest changed): %+v", byID["core.calendar"])
	}
	if byID["core.tailscale"].UpdateAvailable || byID["core.tailscale"].Error != "" {
		t.Fatalf("expected core.tailscale up to date: %+v", byID["core.tailscale"])
	}

	// UpdateAllModules without force updates ONLY the 2 modules that have updates available.
	results, err := mgr.UpdateAllModules(context.Background(), nil, false)
	if err != nil {
		t.Fatalf("UpdateAllModules: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 updated results, got %+v", results)
	}
	for _, r := range results {
		if !r.Updated || r.Error != "" {
			t.Fatalf("expected module %s to update cleanly: %+v", r.ModuleID, r)
		}
		if r.ModuleID == "core.tailscale" {
			t.Fatalf("did not expect up-to-date core.tailscale to be recreated")
		}
	}
}
