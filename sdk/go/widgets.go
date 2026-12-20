package sdk

import "time"

type WidgetMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"` // default | accent | positive | warning | danger | info
}

type WidgetAlert struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// ModuleWidget describes one module's current dashboard state.
type ModuleWidget struct {
	ModuleID    string         `json:"module_id"`
	Title       string         `json:"title"`
	Icon        string         `json:"icon,omitempty"`
	Status      string         `json:"status"`
	StatusText  string         `json:"status_text,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	Metrics     []WidgetMetric `json:"metrics,omitempty"`
	Alerts      []WidgetAlert  `json:"alerts,omitempty"`
	ActionPath  string         `json:"action_path,omitempty"`
	ActionLabel string         `json:"action_label,omitempty"`
	UpdatedAt   time.Time      `json:"updated_at"`
}
