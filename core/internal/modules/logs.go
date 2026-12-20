package modules

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	// DefaultLogTail and MaxLogTail bound how many log lines one request returns.
	DefaultLogTail = 120
	MaxLogTail     = 500
	// maxLogBytes caps the bytes read from the engine for one request.
	maxLogBytes = 4 << 20
	// logFrameHeader is the size of a multiplexed stream frame header:
	// [stream, 0, 0, 0, size (uint32, big endian)].
	logFrameHeader = 8
)

// ansiSequence matches terminal colour and cursor escapes, which mean nothing in a text log view.
var ansiSequence = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// ClampLogTail turns a client-supplied tail value into a usable line count.
func ClampLogTail(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return DefaultLogTail
	}
	return min(max(n, 1), MaxLogTail)
}

// demuxDockerLogs strips the frame headers Docker interleaves into the
// combined stdout/stderr stream of a container without a TTY and returns the
// payloads in arrival order. A stream that does not start with a valid header
// (a TTY container sends raw bytes) is returned unchanged, and a final frame
// cut short by the read limit contributes what is there.
func demuxDockerLogs(raw []byte) []byte {
	if !isLogFrame(raw) {
		return raw
	}
	out := make([]byte, 0, len(raw))
	for len(raw) > 0 {
		if !isLogFrame(raw) {
			// Never drop output: keep whatever follows a corrupt header as it is.
			return append(out, raw...)
		}
		size := uint64(binary.BigEndian.Uint32(raw[4:logFrameHeader]))
		raw = raw[logFrameHeader:]
		if size > uint64(len(raw)) {
			size = uint64(len(raw))
		}
		out = append(out, raw[:size]...)
		raw = raw[size:]
	}
	return out
}

func isLogFrame(raw []byte) bool {
	return len(raw) >= logFrameHeader && raw[0] <= 2 && raw[1] == 0 && raw[2] == 0 && raw[3] == 0
}

func cleanLogText(raw []byte) string {
	text := strings.ToValidUTF8(string(raw), "\uFFFD")
	text = ansiSequence.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\x00", "")
}

// containerLogs returns the last tail lines of a verified managed container's
// stdout and stderr, with timestamps.
func (d *DockerClient) containerLogs(ctx context.Context, info *containerInspect, tail int) (string, error) {
	q := url.Values{}
	q.Set("stdout", "true")
	q.Set("stderr", "true")
	q.Set("timestamps", "true")
	q.Set("tail", strconv.Itoa(min(max(tail, 1), MaxLogTail)))
	_, raw, err := d.doRaw(ctx, http.MethodGet, "/containers/"+url.PathEscape(info.ID)+"/logs?"+q.Encode(), nil, maxLogBytes)
	if err != nil {
		return "", err
	}
	if !info.Config.Tty {
		raw = demuxDockerLogs(raw)
	}
	return cleanLogText(raw), nil
}

// ModuleLogs returns recent log output of a module's managed container.
func (m *Manager) ModuleLogs(ctx context.Context, id string, tail int) (string, error) {
	_, info, err := m.managedContainer(ctx, id)
	if err != nil {
		return "", err
	}
	return m.docker.containerLogs(ctx, info, tail)
}
