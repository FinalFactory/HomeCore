package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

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
