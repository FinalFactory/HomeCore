package modules

import (
	"context"
	"encoding/json"
	"errors"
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

func TestInstalledVersionAndCoreCompatibilityEnforcement(t *testing.T) {
	f := newFakeDocker()
	// c-mail is running v0.1.1 with max Core <0.2.0 (core_too_high on Core 0.2.1!).
	f.containers["c-mail"] = &fakeContainer{
		ID:    "c-mail",
		Name:  "/homecore-mod-mail",
		Image: "ghcr.io/finalfactory/homecore-mail:latest",
		State: "running",
		Labels: map[string]string{
			labelManaged:       "true",
			labelModuleID:      "core.mail",
			labelOCIVersion:    "v0.1.1",
			labelModuleVersion: "0.1.1",
			labelCoreVersion:   ">=0.1.0 <0.2.0",
		},
	}
	// c-cal is running v0.2.0, and its next catalog update requires Core >=0.3.0 (core_too_low!).
	f.containers["c-cal"] = &fakeContainer{
		ID:    "c-cal",
		Name:  "/homecore-mod-calendar",
		Image: "ghcr.io/finalfactory/homecore-calendar:latest",
		State: "running",
		Labels: map[string]string{
			labelManaged:       "true",
			labelModuleID:      "core.calendar",
			labelOCIVersion:    "v0.2.0",
			labelModuleVersion: "0.2.0",
			labelCoreVersion:   ">=0.2.0 <0.3.0",
		},
	}

	baseHandler := f.handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/distribution/") && strings.HasSuffix(p, "/json") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Descriptor": map[string]any{"digest": "sha256:newdigest"},
			})
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json") {
			if strings.Contains(p, "homecore-mail") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"RepoDigests": []string{"ghcr.io/finalfactory/homecore-mail@sha256:old"},
					"Config": map[string]any{
						"Labels": map[string]string{
							labelOCIVersion:       "v0.2.1",
							labelImageCoreVersion: ">=0.2.0 <0.3.0",
						},
					},
				})
				return
			}
			if strings.Contains(p, "homecore-calendar") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"RepoDigests": []string{"ghcr.io/finalfactory/homecore-calendar@sha256:old"},
					"Config": map[string]any{
						"Labels": map[string]string{
							labelOCIVersion:       "v0.3.0",
							labelImageCoreVersion: ">=0.3.0 <0.4.0",
						},
					},
				})
				return
			}
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	mgr := NewManager(nil, nil, srv.URL)
	mgr.coreVersion = "0.2.1"
	mgr.cache = map[string]*ModuleRecord{
		"core.mail": {
			ID:      "core.mail",
			Name:    "Mail Hub",
			Version: "0.2.1",
			Status:  "active",
			Manifest: sdk.Manifest{
				ID:           "core.mail",
				Name:         "Mail Hub",
				Version:      "0.2.1",
				Runtime:      sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-mail:latest", Port: 8081},
				Dependencies: sdk.DependencyConfig{CoreVersion: ">=0.2.0 <0.3.0"},
			},
		},
		"core.calendar": {
			ID:      "core.calendar",
			Name:    "Calendar",
			Version: "0.3.0",
			Status:  "active",
			Manifest: sdk.Manifest{
				ID:           "core.calendar",
				Name:         "Calendar",
				Version:      "0.3.0",
				Runtime:      sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-calendar:latest", Port: 8082},
				Dependencies: sdk.DependencyConfig{CoreVersion: ">=0.3.0 <0.4.0"},
			},
		},
	}

	report, err := mgr.CheckModuleUpdates(context.Background())
	if err != nil {
		t.Fatalf("CheckModuleUpdates: %v", err)
	}
	byID := map[string]ModuleUpdateStatus{}
	for _, r := range report.Results {
		byID[r.ModuleID] = r
	}

	// Mail must report REAL installed version 0.1.1 (NOT catalog 0.2.1) and core_too_high!
	if byID["core.mail"].InstalledVersion != "0.1.1" || byID["core.mail"].AvailableVersion != "0.2.1" {
		t.Fatalf("unexpected mail versions: %+v", byID["core.mail"])
	}
	if byID["core.mail"].Compatibility != string(sdk.CoreCompatTooHigh) || !byID["core.mail"].ForceUpdateRequired {
		t.Fatalf("expected mail core_too_high + ForceUpdateRequired: %+v", byID["core.mail"])
	}

	// Calendar must report core_too_low + BlockedByCore and refuse UpdateModule!
	if byID["core.calendar"].InstalledVersion != "0.2.0" || byID["core.calendar"].Compatibility != string(sdk.CoreCompatTooLow) || !byID["core.calendar"].BlockedByCore {
		t.Fatalf("expected calendar core_too_low + BlockedByCore: %+v", byID["core.calendar"])
	}
	if _, err := mgr.UpdateModule(context.Background(), "core.calendar", ""); !errors.Is(err, ErrCoreIncompatible) {
		t.Fatalf("expected ErrCoreIncompatible when updating calendar on Core 0.2.1, got: %v", err)
	}

	// EnforceCoreCompatibility must automatically force-update core.mail (core_too_high) and leave calendar untouched.
	forced, err := mgr.EnforceCoreCompatibility(context.Background())
	if err != nil {
		t.Fatalf("EnforceCoreCompatibility: %v", err)
	}
	if len(forced) != 1 || forced[0].ModuleID != "core.mail" || !forced[0].Updated || !forced[0].Forced {
		t.Fatalf("expected mail force-updated, got: %+v", forced)
	}

	// Auto-update setting toggles cleanly and retains LastReport.
	st := mgr.GetUpdateSettings(context.Background())
	if !st.AutoCheckEnabled || st.LastReport == nil {
		t.Fatalf("expected default auto-check enabled and persisted last report: %+v", st)
	}
	if err := mgr.SetAutoUpdateCheck(context.Background(), false); err != nil {
		t.Fatalf("SetAutoUpdateCheck: %v", err)
	}
	if st := mgr.GetUpdateSettings(context.Background()); st.AutoCheckEnabled {
		t.Fatalf("expected auto-check disabled after toggle")
	}
}

func TestCheckModuleUpdatesOmitsStaleCatalogAvailableVersion(t *testing.T) {
	f := newFakeDocker()
	// Calendar is running v0.2.4 on :latest while Core's bundled module.yaml still declares 0.2.1.
	f.containers["c-cal"] = &fakeContainer{
		ID:    "c-cal",
		Name:  "/homecore-mod-calendar",
		Image: "ghcr.io/finalfactory/homecore-calendar:latest",
		State: "running",
		Labels: map[string]string{
			labelManaged:    "true",
			labelModuleID:   "core.calendar",
			labelOCIVersion: "v0.2.4",
		},
	}

	baseHandler := f.handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/distribution/") && strings.HasSuffix(p, "/json") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Descriptor": map[string]any{"digest": "sha256:newlatestdigest"},
			})
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"RepoDigests": []string{"ghcr.io/finalfactory/homecore-calendar@sha256:olddigest"},
			})
			return
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	mgr := NewManager(nil, nil, srv.URL)
	mgr.coreVersion = "0.2.5"
	mgr.cache = map[string]*ModuleRecord{
		"core.calendar": {
			ID:      "core.calendar",
			Name:    "Calendar",
			Version: "0.2.1",
			Status:  "active",
			Manifest: sdk.Manifest{
				ID:      "core.calendar",
				Name:    "Calendar",
				Version: "0.2.1",
				Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/finalfactory/homecore-calendar:latest", Port: 8082},
			},
		},
	}

	report, err := mgr.CheckModuleUpdates(context.Background())
	if err != nil {
		t.Fatalf("CheckModuleUpdates: %v", err)
	}
	if len(report.Results) != 1 {
		t.Fatalf("expected 1 result, got %+v", report.Results)
	}
	got := report.Results[0]
	if !got.UpdateAvailable {
		t.Fatalf("expected UpdateAvailable=true for changed :latest digest: %+v", got)
	}
	if got.InstalledVersion != "0.2.4" {
		t.Fatalf("expected InstalledVersion=0.2.4, got %+v", got)
	}
	if got.AvailableVersion != "" {
		t.Fatalf("expected empty AvailableVersion when catalog (0.2.1) <= installed (0.2.4), got %q", got.AvailableVersion)
	}
}
