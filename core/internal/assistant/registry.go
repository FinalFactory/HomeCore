package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/modules"
	sdk "github.com/homecore/homecore/sdk/go"
)

var errModule = errors.New("assistant module unavailable")
var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var toolName = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)+$`)
var moduleRoute = regexp.MustCompile(`^(?:POST )?/assistant/(execute|preview)/[A-Za-z0-9_-]+$`)

type tool struct {
	sdk.AssistantTool
	target  string
	builtin bool
}

type catalog map[string]tool

func (r catalog) definitions() []sdk.AssistantTool {
	list := make([]sdk.AssistantTool, 0, len(r))
	for _, t := range r {
		list = append(list, t.AssistantTool)
	}
	slices.SortFunc(list, func(a, b sdk.AssistantTool) int { return strings.Compare(a.Name, b.Name) })
	return list
}

func schema(required string, optional ...string) object {
	req := strings.Fields(required)
	properties := object{}
	for _, k := range append(slices.Clone(req), optional...) {
		p := object{"type": "string"}
		switch k {
		case "all_day":
			p["type"] = "boolean"
		case "to":
			p = object{"type": "array", "items": object{"type": "string"}, "minItems": 1}
		case "start", "end":
			p["description"] = "RFC3339 timestamp with timezone, midnight UTC for all-day events"
		}
		properties[k] = p
	}
	return object{"type": "object", "properties": properties, "required": req, "additionalProperties": false}
}

func (r catalog) builtins(rec *modules.ModuleRecord) {
	add := func(name, desc, endpoint, scope, risk, summary string, params object, edit ...string) {
		mode := sdk.ConsentHoldToApprove
		if risk == "metadata" {
			mode = sdk.ConsentAutoMetadata
		}
		r[name] = tool{sdk.AssistantTool{Name: name, ModuleID: rec.ID, Description: desc, Endpoint: endpoint, RequiredScope: scope, RiskLevel: risk, ConsentMode: mode, ConsentTemplateDe: summary, ParametersSchema: params, EditableFields: edit}, rec.Endpoint, true}
	}
	switch rec.ID {
	case "core.mail":
		add("mail.search_messages", "Search mail by query. Returns message IDs, account IDs, subjects, senders and dates only.", "GET /messages", "mail:read_list", "metadata", "E-Mail-Metadaten durchsuchen", schema("", "query"))
		add("mail.read_message", "Read one email by message_id.", "GET /messages/{id}", "mail:read_body", "read_sensitive", "Eine E-Mail im Klartext lesen", schema("message_id"))
		read := r["mail.read_message"]
		read.PreviewEndpoint = "POST /assistant/preview/read_message"
		r[read.Name] = read
		add("mail.send_message", "Send an email from an account_id obtained from mail search.", "POST /send", "mail:send", "write", "Diese E-Mail senden", schema("account_id to subject body"), "account_id", "to", "subject", "body")
	case "core.calendar":
		add("calendar.list_events", "List event titles and dates in a date range (YYYY-MM-DD or RFC3339).", "GET /events", "calendar:read", "metadata", "Kalendertermine auflisten", schema("", "from", "to"))
		add("calendar.create_event", "Create an event in the default calendar.", "POST /events", "calendar:write", "write", "Diesen Termin eintragen", schema("title start end", "all_day", "location", "description"), "title", "start", "end", "all_day", "location", "description")
	}
}

func validRoute(endpoint, kind string) bool {
	m := moduleRoute.FindStringSubmatch(endpoint)
	return m != nil && m[1] == kind
}

func (r catalog) register(rec *modules.ModuleRecord, t sdk.AssistantTool) {
	prefix := strings.TrimPrefix(rec.ID, "core.") + "."
	if t.ModuleID != rec.ID || !strings.HasPrefix(t.Name, prefix) || !toolName.MatchString(t.Name) ||
		strings.Contains(t.Name, "__") || len(wire(t.Name)) > 64 || !modules.ValidScope(rec.ID, t.RequiredScope) {
		return
	}
	if !validRoute(t.Endpoint, "execute") || t.PreviewEndpoint != "" && !validRoute(t.PreviewEndpoint, "preview") || t.ParametersSchema["type"] != "object" {
		return
	}
	if _, exists := r[t.Name]; exists {
		return
	}
	switch t.ConsentMode {
	case sdk.ConsentForbiddenRaw:
		return
	case sdk.ConsentAutoMetadata:
		// Automatic access is limited to explicit, read-only metadata capabilities.
		if t.RiskLevel != "metadata" || !strings.HasSuffix(t.RequiredScope, ":read_metadata") || rec.ID == "core.finance" || rec.ID == "core.accounting" {
			t.ConsentMode = sdk.ConsentHoldToApprove
		}
	case sdk.ConsentHoldToApprove, "":
		t.ConsentMode = sdk.ConsentHoldToApprove
	default:
		return
	}
	if rec.ID == "core.accounting" {
		switch t.Name {
		case "accounting.get_audit_bundle", "accounting.inspect_booking", "accounting.get_tax_summary", "accounting.propose_audit_findings":
		default:
			return
		}
		if t.PreviewEndpoint == "" || strings.Contains(t.RequiredScope, "raw") {
			return
		}
	}
	r[t.Name] = tool{t, rec.Endpoint, false}
}

func (s *Service) discover(ctx context.Context, u *auth.User) catalog {
	r := catalog{}
	for _, rec := range s.modules.List(ctx) {
		if rec.Status != "active" {
			continue
		}
		r.builtins(rec)
		token, err := s.modules.IssueTokenFor(rec, u)
		if err != nil {
			continue
		}
		var resp sdk.AssistantToolsResponse
		sub, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = moduleJSON(sub, rec.Endpoint, "GET", "/assistant/tools", token, nil, &resp)
		cancel()
		if err == nil {
			for _, t := range resp.Tools {
				r.register(rec, t)
			}
		}
	}
	return r
}

func (s *Service) Tools(ctx context.Context, u *auth.User) sdk.AssistantToolsResponse {
	return sdk.AssistantToolsResponse{Tools: s.discover(ctx, u).definitions()}
}

var moduleClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect}

func moduleJSON(ctx context.Context, base, method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return ErrInvalid
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return errModule
	}
	req.Header.Set(sdk.HeaderModuleToken, token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := moduleClient.Do(req)
	if err != nil {
		return errModule
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 || decode(io.LimitReader(res.Body, 4<<20), out) != nil {
		return errModule
	}
	return nil
}

func str(a object, k string) string { v, _ := a[k].(string); return v }

func (t tool) validate(a object) error {
	if a == nil {
		return ErrInvalid
	}
	if !t.builtin {
		return nil
	} // Dynamic modules validate their own schema during preview.
	fields := t.ParametersSchema["properties"].(object)
	for k, v := range a {
		if _, ok := fields[k]; !ok {
			return ErrInvalid
		}
		switch k {
		case "all_day":
			if _, ok := v.(bool); !ok {
				return ErrInvalid
			}
		case "to":
			list, ok := v.([]any)
			if !ok || len(list) == 0 {
				return ErrInvalid
			}
			for _, addr := range list {
				value, ok := addr.(string)
				if !ok {
					return ErrInvalid
				}
				if _, err := mail.ParseAddress(value); err != nil {
					return ErrInvalid
				}
			}
		default:
			value, ok := v.(string)
			if !ok || strings.ContainsRune(value, 0) {
				return ErrInvalid
			}
			if (k == "message_id" || k == "account_id") && !identifier.MatchString(value) {
				return ErrInvalid
			}
			if k == "subject" && strings.ContainsAny(value, "\r\n") {
				return ErrInvalid
			}
		}
	}
	for _, k := range t.ParametersSchema["required"].([]string) {
		if a[k] == nil || k != "to" && strings.TrimSpace(str(a, k)) == "" {
			return ErrInvalid
		}
	}
	if t.Name == "calendar.create_event" {
		start, e1 := time.Parse(time.RFC3339, str(a, "start"))
		end, e2 := time.Parse(time.RFC3339, str(a, "end"))
		if e1 != nil || e2 != nil || !end.Truncate(time.Second).After(start.Truncate(time.Second)) || a["all_day"] == true && (!start.Equal(start.Truncate(24*time.Hour)) || !end.Equal(end.Truncate(24*time.Hour))) {
			return ErrInvalid
		}
	}
	return nil
}

func (s *Service) preview(ctx context.Context, u *auth.User, t tool, a object, provider string) (sdk.ToolPreviewResponse, error) {
	p := sdk.ToolPreviewResponse{SummaryText: t.ConsentTemplateDe, PrivacyMode: "plaintext", PrivacyBadge: "Klartext", PreviewPayload: a}
	if err := t.validate(a); err != nil {
		return p, err
	}
	if t.PreviewEndpoint != "" {
		rec := s.modules.Get(t.ModuleID)
		if rec == nil || rec.Endpoint != t.target {
			return p, ErrForbidden
		}
		token, err := s.modules.IssueTokenFor(rec, u)
		if err != nil {
			return p, err
		}
		req := sdk.ToolPreviewRequest{ToolName: t.Name, Arguments: a, UserID: u.ID, Provider: provider}
		p = sdk.ToolPreviewResponse{}
		if err = moduleJSON(ctx, t.target, "POST", strings.TrimPrefix(t.PreviewEndpoint, "POST "), token, req, &p); err != nil {
			return p, err
		}
		if p.PreviewPayload == nil || p.SummaryText == "" || p.PrivacyBadge == "" {
			return p, ErrInvalid
		}
		if t.ModuleID == "core.accounting" && !slices.Contains([]string{"pseudonymized", "reference_censored", "redacted"}, p.PrivacyMode) {
			return p, ErrForbidden
		}
	}
	if p.SummaryText == "" {
		p.SummaryText = t.Description
	}
	p.SummaryText = strings.ReplaceAll(p.SummaryText, "{{provider}}", provider)
	return p, nil
}

func (t tool) run(ctx context.Context, u *auth.User, token, id string, a object) (sdk.ToolExecuteResponse, error) {
	var resp sdk.ToolExecuteResponse
	if !t.builtin {
		req := sdk.ToolExecuteRequest{ToolName: t.Name, Arguments: a, UserID: u.ID, ConsentID: id}
		err := moduleJSON(ctx, t.target, "POST", strings.TrimPrefix(t.Endpoint, "POST "), token, req, &resp)
		return resp, err
	}
	method, path, _ := strings.Cut(t.Endpoint, " ")
	var body any
	var key string
	var keep []string
	switch t.Name {
	case "mail.search_messages":
		path += "?limit=25&view=all&q=" + url.QueryEscape(str(a, "query"))
		key = "messages"
		keep = []string{"id", "account_id", "account_email", "from_addr", "subject", "received_at"}
	case "calendar.list_events":
		path += "?" + url.Values{"from": {str(a, "from")}, "to": {str(a, "to")}}.Encode()
		key = "events"
		keep = []string{"id", "title", "start_iso", "end_iso", "all_day"}
	case "mail.read_message":
		path = "/messages/" + str(a, "message_id")
	case "mail.send_message":
		body = object{"account_id": a["account_id"], "to": a["to"], "subject": a["subject"], "body_plain": a["body"]}
	case "calendar.create_event":
		body = object{"title": a["title"], "start_iso": a["start"], "end_iso": a["end"], "all_day": a["all_day"], "description": a["description"], "location": a["location"]}
	default:
		return resp, ErrForbidden
	}
	var result object
	if err := moduleJSON(ctx, t.target, method, path, token, body, &result); err != nil {
		return resp, err
	}
	switch {
	case key != "":
		rows, ok := result[key].([]any)
		if !ok {
			return resp, errModule
		}
		out := []object{}
		for _, entry := range rows {
			row, ok := entry.(object)
			if !ok {
				return resp, errModule
			}
			item := object{}
			for _, k := range keep {
				if v, ok := row[k].(string); ok {
					item[k] = v
				} else if b, ok := row[k].(bool); ok {
					item[k] = b
				}
			}
			out = append(out, item)
		}
		resp.Result = object{key: out}
	case t.Name == "mail.read_message":
		resp.Result = object{"message_id": a["message_id"], "body": str(result, "body")}
	default:
		resp.Result = object{"success": true, "id": str(result, "id")}
	}
	return resp, nil
}

func fingerprint(t tool) string { return digest(t.AssistantTool, t.target) }
