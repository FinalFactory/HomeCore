package sdk

type ConsentMode string

const (
	ConsentAutoMetadata  ConsentMode = "auto_metadata"
	ConsentHoldToApprove ConsentMode = "hold_to_approve"
	ConsentForbiddenRaw  ConsentMode = "forbidden_raw"
)

type AssistantTool struct {
	Name              string         `json:"name"`
	ModuleID          string         `json:"module_id"`
	Description       string         `json:"description"`
	Endpoint          string         `json:"endpoint"`
	PreviewEndpoint   string         `json:"preview_endpoint"`
	RequiredScope     string         `json:"required_scope"`
	RiskLevel         string         `json:"risk_level"`
	ConsentMode       ConsentMode    `json:"consent_mode"`
	ConsentTemplateDe string         `json:"consent_template_de"`
	EditableFields    []string       `json:"editable_fields"`
	ParametersSchema  map[string]any `json:"parameters_schema"`
}

type AssistantToolsResponse struct {
	Tools []AssistantTool `json:"tools"`
}

type ToolPreviewRequest struct {
	ToolName  string         `json:"tool_name"`
	Arguments map[string]any `json:"arguments"`
	UserID    string         `json:"user_id"`
	Provider  string         `json:"provider"`
}

type ToolPreviewResponse struct {
	SummaryText    string         `json:"summary_text"`
	PrivacyMode    string         `json:"privacy_mode"`
	PrivacyBadge   string         `json:"privacy_badge"`
	PreviewPayload any            `json:"preview_payload"`
	EditableArgs   map[string]any `json:"editable_args"`
}

type ToolExecuteRequest struct {
	ToolName  string         `json:"tool_name"`
	Arguments map[string]any `json:"arguments"`
	UserID    string         `json:"user_id"`
	ConsentID string         `json:"consent_id"`
}

type ToolExecuteResponse struct {
	Result              any    `json:"result"`
	RedactionMapRef     string `json:"redaction_map_ref"`
	RehydrationEndpoint string `json:"rehydration_endpoint"`
}
