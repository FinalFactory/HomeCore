package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	sdk "github.com/homecore/homecore/sdk/go"
)

func tools() []sdk.AssistantTool {
	var list []sdk.AssistantTool
	for _, name := range []string{"get_summary", "search_transactions"} {
		props := object{"scope": object{"type": "string", "enum": []string{"all", "private", "business"}}}
		scope := "finance:read_analytics"
		desc := "Monthly cashflow, balances and category totals by scope."
		if name == "search_transactions" {
			scope = "finance:read_transactions"
			desc = "Search up to 50 bank transactions. Pseudonymize to omit names, bank identifiers and free text."
			props["query"] = object{"type": "string"}
			props["pseudonymize"] = object{"type": "boolean"}
		}
		list = append(list, sdk.AssistantTool{Name: "finance." + name, ModuleID: "core.finance", Description: desc, Endpoint: "POST /assistant/execute/" + name, PreviewEndpoint: "POST /assistant/preview/" + name, RequiredScope: scope, RiskLevel: "read_sensitive", ConsentMode: sdk.ConsentHoldToApprove, ConsentTemplateDe: "{{provider}} möchte Finanzdaten lesen. Daten prüfen und zum Freigeben halten.", ParametersSchema: object{"type": "object", "properties": props, "additionalProperties": false}})
	}
	return list
}

func (s Server) tool(tool sdk.AssistantTool, execute bool) handler {
	return func(r *http.Request) (any, error) {
		var v struct {
			Tool     string                     `json:"tool_name"`
			User     string                     `json:"user_id"`
			Consent  string                     `json:"consent_id"`
			Provider string                     `json:"provider"`
			Args     map[string]json.RawMessage `json:"arguments"`
		}
		if read(r, &v) != nil {
			return nil, bad
		}
		c := sdk.ClaimsFromContext(r.Context())
		if c.Subject == "" || v.User != c.Subject || v.Tool != tool.Name {
			return nil, denied
		}
		if execute && (c.ModuleID != "core.assistant" || len(c.API) != 1 || c.API[0] != tool.RequiredScope || v.Consent == "" || c.ExpiresAt-c.IssuedAt > 60) {
			return nil, denied
		}
		var scope, q string
		var pseudo bool
		for k, raw := range v.Args {
			if _, ok := tool.ParametersSchema["properties"].(object)[k]; !ok {
				return nil, bad
			}
			target := map[string]any{"scope": &scope, "query": &q, "pseudonymize": &pseudo}[k]
			if string(raw) == "null" || json.Unmarshal(raw, target) != nil {
				return nil, bad
			}
		}
		if scope == "" {
			scope = "all"
		}
		if scope != "all" && scope != "business" && scope != "private" {
			return nil, bad
		}
		var data json.RawMessage
		var err error
		mode, badge, summary := "aggregate", "Summen", "Finanzübersicht"
		if tool.Name == "finance.get_summary" {
			data, err = s.overview(r.Context(), scope)
		} else {
			mode, badge = "plain", "Klartext"
			fields := "counterparty_name,normalized_merchant,purpose"
			if pseudo {
				mode, badge = "pseudonymized", "Pseudonymisiert"
				fields = `'VENDOR_'||dense_rank() over(order by coalesce(normalized_merchant,counterparty_name))::text as vendor`
			}
			data, err = s.one(r.Context(), `select coalesce(json_agg(t),'[]') from (select booking_date,amount_cents,currency,status,`+fields+` from finance_entries where ($1='%%' or `+match+`) and `+scoped+` order by booking_date desc,id limit 50)t`, sdk.LikePattern(q), scope)
			var rows []json.RawMessage
			if err == nil {
				err = json.Unmarshal(data, &rows)
			}
			summary = fmt.Sprintf("%d Buchungen · %s", len(rows), badge)
		}
		if err != nil {
			return nil, err
		}
		if execute {
			return sdk.ToolExecuteResponse{Result: data}, nil
		}
		return sdk.ToolPreviewResponse{SummaryText: summary + " · " + scope, PrivacyMode: mode, PrivacyBadge: badge, PreviewPayload: data}, nil
	}
}
