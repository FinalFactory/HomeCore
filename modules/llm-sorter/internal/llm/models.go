package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type PullProgress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

var pullTransport = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		ResponseHeaderTimeout: 30 * time.Second,
	},
}

type Model struct {
	Name          string `json:"name"`
	Size          int64  `json:"size"`
	ParameterSize string `json:"parameter_size"`
	Family        string `json:"family"`
}

// Models also serves as a lightweight connectivity check without sending mail.
func (c Client) Models(ctx context.Context) ([]Model, error) {
	if err := c.Config.Validate(); err != nil {
		return nil, err
	}
	endpoint, timeout := strings.TrimRight(c.Config.Endpoint, "/")+"/api/tags", 5*time.Second
	if c.Config.Provider == "openai" {
		endpoint, timeout = c.openAIURL("/models"), 8*time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.send(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var reply struct {
		Models []struct {
			Name    string
			Size    int64
			Details struct {
				ParameterSize string `json:"parameter_size"`
				Family        string
			}
		}
		Data []struct{ ID string }
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	invalid := errors.New("invalid model list from provider")
	if err != nil || json.Unmarshal(raw, &reply) != nil {
		return nil, invalid
	}
	models := []Model{}
	if c.Config.Provider == "openai" {
		if reply.Data == nil {
			return nil, invalid
		}
		for _, m := range reply.Data {
			models = append(models, Model{Name: m.ID})
		}
	} else {
		if reply.Models == nil {
			return nil, invalid
		}
		for _, m := range reply.Models {
			if m.Name != "" {
				models = append(models, Model{m.Name, m.Size, m.Details.ParameterSize, m.Details.Family})
			}
		}
	}
	return models, nil
}

// PullModel asks an Ollama server to download c.Config.Model via POST /api/pull
// and invokes onProgress for each streamed NDJSON status line.
func (c Client) PullModel(ctx context.Context, onProgress func(PullProgress)) error {
	if c.Config.Provider != "ollama" {
		return errors.New("model pull is only supported for Ollama")
	}
	if err := c.Config.Validate(); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"model":  strings.TrimSpace(c.Config.Model),
		"stream": true,
	})
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(c.Config.Endpoint, "/") + "/api/pull"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := pullTransport.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("provider unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("provider HTTP %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sawSuccess := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt PullProgress
		if json.Unmarshal([]byte(line), &evt) != nil {
			continue
		}
		if evt.Error != "" {
			return errors.New("ollama pull failed: " + evt.Error)
		}
		if evt.Status == "success" {
			sawSuccess = true
		}
		if onProgress != nil {
			onProgress(evt)
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("pull stream interrupted: %w", err)
	}
	if !sawSuccess {
		return errors.New("ollama pull ended before completion")
	}
	return nil
}
