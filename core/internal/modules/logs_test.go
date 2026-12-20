package modules

import (
	"encoding/binary"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

// logFrame builds one multiplexed frame the way the Docker Engine sends it.
func logFrame(stream byte, payload string) []byte {
	header := make([]byte, logFrameHeader)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
	return append(header, payload...)
}

func TestDemuxDockerLogs(t *testing.T) {
	stdout := logFrame(1, "2026-01-02T03:04:05Z listening on :8081\n")
	stderr := logFrame(2, "2026-01-02T03:04:06Z sync failed\n")
	const plain = "2026-01-02T03:04:05Z listening on :8081\n2026-01-02T03:04:06Z sync failed\n"

	// A payload that itself looks like a header must not be taken for one.
	tricky := "\x01\x00\x00\x00\x00\x00\x00\x02hi"

	// A frame larger than one 64 KiB read still has a single header.
	big := strings.Repeat("x", 70_000)

	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"empty", nil, ""},
		{"stdout and stderr interleaved", append(append([]byte{}, stdout...), stderr...), plain},
		{"stdin frame", logFrame(0, "echo\n"), "echo\n"},
		{"empty frame between lines", append(append(logFrame(1, "a\n"), logFrame(1, "")...), logFrame(2, "b\n")...), "a\nb\n"},
		{"payload resembling a header", logFrame(1, tricky), tricky},
		{"large frame", logFrame(1, big), big},
		{"final frame cut short by the read limit", append(append([]byte{}, stdout...), stderr[:len(stderr)-6]...), plain[:len(plain)-6]},
		{"header cut short", append(append([]byte{}, stdout...), stderr[:5]...), plain[:len(stdout)-logFrameHeader] + string(stderr[:5])},
		{"tty stream without framing", []byte("plain tty output\n"), "plain tty output\n"},
		{"corrupt header after a good frame", append(logFrame(1, "ok\n"), []byte("garbage that is not a frame")...), "ok\ngarbage that is not a frame"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(demuxDockerLogs(tc.in)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCleanLogText(t *testing.T) {
	got := cleanLogText([]byte("\x1b[32mINFO\x1b[0m ready\r\nbad \xff byte\x00\n"))
	if want := "INFO ready\nbad \uFFFD byte\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestClampLogTail(t *testing.T) {
	for raw, want := range map[string]int{
		"":                     DefaultLogTail,
		"abc":                  DefaultLogTail,
		"12.5":                 DefaultLogTail,
		"99999999999999999999": DefaultLogTail,
		"-5":                   1,
		"0":                    1,
		"1":                    1,
		" 40 ":                 40,
		"120":                  120,
		"500":                  MaxLogTail,
		"501":                  MaxLogTail,
	} {
		if got := ClampLogTail(raw); got != want {
			t.Errorf("ClampLogTail(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestModuleLogs(t *testing.T) {
	fd := newFakeDocker()
	srv := httptest.NewServer(fd.handler())
	defer srv.Close()
	mgr := NewManager(nil, nil, srv.URL)
	mgr.cache["community.notes"] = &ModuleRecord{
		ID: "community.notes", Name: "Notes", Version: "1.0.0", Status: "active",
		Manifest: sdk.Manifest{ID: "community.notes", Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/example/notes:1.0.0", Port: 8090}},
	}
	mgr.cache["community.remote"] = &ModuleRecord{
		ID: "community.remote", Status: "active",
		Manifest: sdk.Manifest{ID: "community.remote", Runtime: sdk.RuntimeConfig{Type: "remote"}},
	}
	ctx := t.Context()

	if _, err := mgr.ModuleLogs(ctx, "community.missing", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown module: %v", err)
	}
	if _, err := mgr.ModuleLogs(ctx, "community.remote", 10); !errors.Is(err, ErrNotContainer) {
		t.Fatalf("non-container module: %v", err)
	}
	if _, err := mgr.ModuleLogs(ctx, "community.notes", 10); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("module without a container: %v", err)
	}

	rec, err := mgr.InstallModule(ctx, "community.notes", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	container := fd.containers[rec.Container.ID]
	container.Logs = []fakeLogLine{
		{1, "2026-01-02T03:04:05Z starting\n"},
		{1, "2026-01-02T03:04:06Z \x1b[32mready\x1b[0m\n"},
		{2, "2026-01-02T03:04:07Z warning: slow disk\n"},
	}

	got, err := mgr.ModuleLogs(ctx, "community.notes", 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := "2026-01-02T03:04:06Z ready\n2026-01-02T03:04:07Z warning: slow disk\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	query := fd.logQueries[len(fd.logQueries)-1]
	for _, part := range []string{"stdout=true", "stderr=true", "timestamps=true", "tail=2"} {
		if !strings.Contains(query, part) {
			t.Errorf("log query %q lacks %s", query, part)
		}
	}

	// The engine is never asked for more than the cap, whatever the caller passes.
	if _, err := mgr.ModuleLogs(ctx, "community.notes", 1_000_000); err != nil {
		t.Fatal(err)
	}
	if query := fd.logQueries[len(fd.logQueries)-1]; !strings.Contains(query, "tail=500") {
		t.Errorf("uncapped log query %q", query)
	}

	// A TTY container sends an unframed stream, which must come through untouched.
	container.Tty = true
	got, err = mgr.ModuleLogs(ctx, "community.notes", 1)
	if err != nil || got != "2026-01-02T03:04:07Z warning: slow disk\n" {
		t.Fatalf("tty logs: %q %v", got, err)
	}

	// A container that carries the module's name but not HomeCore's label is off limits.
	container.Labels[labelManaged] = "false"
	fd.containers["rogue"] = &fakeContainer{
		ID: "rogue", Name: "/rogue", State: "running",
		Labels: map[string]string{labelManaged: "true", labelModuleID: "community.other"},
		Logs:   []fakeLogLine{{1, "private\n"}},
	}
	if got, err := mgr.ModuleLogs(ctx, "community.notes", 10); err == nil {
		t.Fatalf("read logs of an unmanaged container: %q", got)
	}
	if _, err := mgr.docker.verifyManaged(ctx, "rogue", "community.notes"); err == nil {
		t.Fatal("verified a container of another module")
	}
}

func TestModuleLogsNeedDocker(t *testing.T) {
	mgr := NewManager(nil, nil, "")
	if _, err := mgr.ModuleLogs(t.Context(), "core.mail", 10); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("got %v", err)
	}
}
