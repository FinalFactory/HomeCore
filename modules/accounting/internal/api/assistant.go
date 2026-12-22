package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/redactor"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
)

const readScope = "accounting:read_pseudonymized"
const writeScope = "accounting:write_findings"

type tool struct {
	name, desc, scope string
	fields            map[string]string
}

var catalog = []tool{
	{"get_audit_bundle", "Buchungen und Prüfhinweise prüfen", readScope, map[string]string{"period": "string", "include_drafts": "boolean", "focus_area": "string"}},
	{"inspect_booking", "Einzelbuchung prüfen", readScope, map[string]string{"booking_id": "string"}},
	{"get_tax_summary", "Steuersummen prüfen", readScope, map[string]string{"year": "integer", "quarter_optional": "integer"}},
	{"propose_audit_findings", "Prüfhinweis speichern", writeScope, map[string]string{"booking_id": "string", "title": "string", "explanation": "string", "suggested_fix": "string", "severity": "string"}},
}

func (s Server) assistant(m *http.ServeMux) {
	var list sdk.AssistantToolsResponse
	for _, t := range catalog {
		props := map[string]any{}
		for k, v := range t.fields {
			props[k] = map[string]string{"type": v}
		}
		risk := "read_sensitive"
		if t.scope == writeScope {
			risk = "write"
		}
		list.Tools = append(list.Tools, sdk.AssistantTool{Name: "accounting." + t.name, ModuleID: "core.accounting", Description: t.desc, Endpoint: "POST /assistant/execute/" + t.name, PreviewEndpoint: "POST /assistant/preview/" + t.name, RequiredScope: t.scope, RiskLevel: risk, ConsentMode: sdk.ConsentHoldToApprove, ConsentTemplateDe: t.desc + " · Pseudonymisierte Daten mit {{provider}} teilen", ParametersSchema: map[string]any{"type": "object", "properties": props, "additionalProperties": false}})
		for _, stage := range []string{"preview", "execute"} {
			m.HandleFunc("POST /assistant/"+stage+"/"+t.name, func(w http.ResponseWriter, r *http.Request) {
				c := sdk.ClaimsFromContext(r.Context())
				execute := stage == "execute"
				if execute && (c.ModuleID != "core.assistant" || !c.HasAPI(t.scope)) || !execute && c.ModuleID != "core" {
					http.Error(w, "forbidden", 403)
					return
				}
				var req struct {
					Tool     string          `json:"tool_name"`
					User     string          `json:"user_id"`
					Consent  string          `json:"consent_id"`
					Args     json.RawMessage `json:"arguments"`
					Provider string
				}
				if sdk.DecodeJSON(w, r, 128<<10, &req) != nil || req.Tool != "accounting."+t.name || req.User != c.Subject || execute && req.Consent == "" {
					http.Error(w, "invalid request", 400)
					return
				}
				payload, e := s.payload(r.Context(), t, req.Args, execute, req.Consent)
				if e != nil {
					http.Error(w, "invalid tool arguments or data unavailable", 400)
					return
				}
				if !execute {
					write(w, sdk.ToolPreviewResponse{PrivacyMode: "pseudonymized", PrivacyBadge: "Pseudonymisiert", PreviewPayload: payload, SummaryText: t.desc})
					return
				}
				write(w, sdk.ToolExecuteResponse{Result: payload, RedactionMapRef: "accounting:" + vault.Hash([]byte(req.Consent)), RehydrationEndpoint: "/m/core.accounting/pseudonyms/resolve"})
			})
		}
	}
	m.HandleFunc("GET /assistant/tools", func(w http.ResponseWriter, r *http.Request) { write(w, list) })
}

func (s Server) payload(ctx context.Context, t tool, raw []byte, execute bool, consent string) (any, error) {
	var a struct {
		Period                       string
		Year                         int
		Quarter                      int    `json:"quarter_optional"`
		Drafts                       bool   `json:"include_drafts"`
		Focus                        string `json:"focus_area"`
		ID                           string `json:"booking_id"`
		Title, Explanation, Severity string
		Fix                          string `json:"suggested_fix"`
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || keys == nil {
		return nil, bad
	}
	for k := range keys {
		if _, ok := t.fields[k]; !ok {
			return nil, bad
		}
	}
	if e := json.NewDecoder(bytes.NewReader(raw)).Decode(&a); e != nil {
		return nil, e
	}
	if a.ID != "" && uuid.Validate(a.ID) != nil {
		return nil, bad
	}
	f, e := redactor.Load(ctx, s.DB)
	if e != nil {
		return nil, e
	}
	switch t.name {
	case "inspect_booking":
		b, e := ledger.Get(ctx, s.DB, a.ID)
		if e != nil {
			return nil, e
		}
		return f.Booking(b), nil
	case "get_tax_summary":
		if a.Quarter < 0 || a.Quarter > 4 {
			return nil, bad
		}
		rows, e := ledger.Report(ctx, s.DB, a.Year, a.Quarter)
		if e != nil {
			return nil, e
		}
		for j := range rows {
			switch rows[j].Tab {
			case "ZM", "AVEÜR":
				rows[j].Code = "REDACTED"
			}
		}
		return rows, nil
	case "propose_audit_findings":
		if a.Title == "" {
			return nil, bad
		}
		if a.Severity == "" {
			a.Severity = "info"
		}
		switch a.Severity {
		case "warning", "info", "critical":
		default:
			return nil, bad
		}
		// Never echo arbitrary model text. The local finding contains the scrubbed recommendation.
		title, explanation, fix := f.Scrub(a.Title), f.Scrub(a.Explanation), f.Scrub(a.Fix)
		if execute {
			_, e = s.DB.Exec(ctx, `insert into acc.audit_findings(source,severity,rule_code,booking_id,title,explanation,suggested_fix,fingerprint) values('ai_chat',$1,'AI_REVIEW',nullif($2,'')::uuid,$3,$4,$5,$6) on conflict(fingerprint) do nothing`, a.Severity, a.ID, title, explanation, fix, "ai:"+consent)
			if e != nil {
				return nil, e
			}
		}
		return map[string]string{"action": "propose_audit_findings", "booking_id": a.ID, "severity": a.Severity, "title": f.Text(title), "explanation": f.Text(explanation), "suggested_fix": f.Text(fix)}, nil
	}
	if a.Period == "" {
		a.Period = fmt.Sprint(time.Now().Year())
	}
	_, start, end, e := ledger.Period(a.Period)
	if e != nil {
		return nil, e
	}
	cond := `payment_date>=$1 and payment_date<$2 and ($3 or entry_type<>'draft') and ` + ledger.Active
	bs, e := db.List[ledger.Booking](ctx, s.DB, "select to_jsonb(b) from acc.bookings b where "+cond+" order by b.id", start, end, a.Drafts)
	if e != nil {
		return nil, e
	}
	items := []map[string]any{}
	for _, b := range bs {
		if a.Focus == "" || strings.EqualFold(b.Direction, a.Focus) || strings.EqualFold(b.Rule, a.Focus) || a.Focus == "all" {
			items = append(items, f.Booking(b))
		}
	}
	findings, e := db.List[json.RawMessage](ctx, s.DB, `select jsonb_build_object('rule',rule_code,'severity',severity,'booking_id',booking_id) from acc.audit_findings where source='deterministic' and status='open' and (booking_id in(select id from acc.bookings b where `+cond+`) or fingerprint like $4) order by fingerprint`, start, end, a.Drafts, "%:"+a.Period[:4])
	if e != nil {
		return nil, e
	}
	return map[string]any{"bookings": items, "findings": findings}, nil
}

var bad = errors.New("invalid request")
