package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/finalfactory/finalcloud/modules/finance/internal/fints"
	"github.com/finalfactory/finalcloud/modules/finance/internal/tagger"
	"github.com/finalfactory/finalcloud/modules/finance/internal/ui"
	sdk "github.com/finalfactory/finalcloud/sdk/go"
	"github.com/finalfactory/finalcloud/sdk/go/moduleui"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Server struct {
	*fints.Service
	Tagger *tagger.Tagger
}
type object = map[string]any
type handler func(*http.Request) (any, error)
type problem int

func (p problem) Error() string { return http.StatusText(int(p)) }

type msgErr struct {
	code int
	msg  string
}

func (m msgErr) Error() string { return m.msg }

const (
	bad    problem = 400
	denied problem = 403
)

func serve(fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
		data, err := fn(r)
		if err != nil {
			code := 500
			errMsg := ""
			var p problem
			var me msgErr
			var dbErr *pgconn.PgError
			switch {
			case errors.As(err, &me):
				code = me.code
				errMsg = me.msg
			case errors.As(err, &p):
				code = int(p)
			case errors.Is(err, pgx.ErrNoRows):
				code = 404
			case errors.Is(err, fints.ErrBlocked):
				code = 409
			case errors.As(err, &dbErr) && strings.HasPrefix(dbErr.Code, "22"):
				code = 400
			case dbErr != nil && strings.HasPrefix(dbErr.Code, "23"):
				code = 409
			}
			if errMsg == "" {
				errMsg = http.StatusText(code)
			}
			w.WriteHeader(code)
			data = object{"error": errMsg}
		}
		_ = json.NewEncoder(w).Encode(data)
	}
}

func read(r *http.Request, v any) error {
	if sdk.DecodeJSON(nil, r, 12<<20, v) != nil {
		return bad
	}
	return nil
}

func (s Server) one(ctx context.Context, q string, args ...any) (json.RawMessage, error) {
	var data json.RawMessage
	err := s.Pool.QueryRow(ctx, q, args...).Scan(&data)
	return data, err
}

func (s Server) Routes(keys *sdk.PublicKeyProvider) http.Handler {
	mux := http.NewServeMux()
	moduleui.Mount(mux, ui.Assets)
	add := func(path string, h handler) { mux.HandleFunc(path, serve(h)) }
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.Pool.Ping(r.Context()) != nil {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	add("GET /widget", s.widget)
	add("GET /search", s.search)
	add("GET /overview", func(r *http.Request) (any, error) { return s.overview(r.Context(), r.URL.Query().Get("scope")) })
	add("GET /analytics", s.analytics)
	add("GET /merchants", s.listMerchants)
	add("GET /merchants/profile", s.getMerchantProfile)
	add("PUT /merchants/profile", s.saveMerchantProfile)
	add("GET /settings/ai", s.getAISettings)
	add("PUT /settings/ai", s.saveAISettings)
	add("GET /ai/providers", s.aiProviders)
	add("GET /ai/status", s.aiStatus)
	add("GET /ai/models", s.aiModels)
	add("POST /ai/test", s.aiTest)
	add("POST /ai/run", s.aiRun)
	add("POST /rules/run", s.runRules)
	add("GET /banks/lookup", func(r *http.Request) (any, error) { return fints.Lookup(r.URL.Query().Get("blz")), nil })
	add("GET /connections", s.connections)
	add("GET /connections/{id}", s.connections)
	add("POST /connections", s.configure)
	add("PUT /connections/{id}", s.configure)
	add("POST /connections/{id}/unlock", s.configure)
	add("DELETE /connections/{id}", s.remove)
	add("POST /connections/{id}/sync", s.sync)
	add("POST /tan-sessions/{session}/resume", s.sync)
	add("GET /tan-sessions", func(r *http.Request) (any, error) {
		return s.one(r.Context(), `select coalesce(json_agg(to_jsonb(t)-'encrypted_paused_blob' order by expires_at),'[]') from finance_tan_sessions t where expires_at>now() and status='pending'`)
	})
	for _, path := range []string{"preview", "commit"} {
		add("POST /import/"+path, s.statement)
	}
	for table := range resources {
		add("GET /"+table, s.resource)
		add("GET /"+table+"/{id}", s.resource)
		add("POST /"+table, s.resource)
		for _, method := range []string{"PUT", "PATCH", "DELETE"} {
			add(method+" /"+table+"/{id}", s.resource)
		}
	}
	add("GET /transactions", s.transactions)
	mux.HandleFunc("GET /transactions/export.csv", s.exportCSV)
	add("GET /transactions/{id}", s.detail)
	add("POST /transactions", s.createEntry)
	add("POST /transactions/bulk", s.bulkTransactions)
	add("PATCH /transactions/{id}", s.edit)
	add("PUT /transactions/{id}", s.edit)
	add("DELETE /transactions/{id}", s.deleteEntry)
	add("POST /transactions/{id}/promote", s.promote)
	add("POST /transactions/{id}/reset", s.resetTransaction)
	add("POST /transactions/{id}/retag", s.retagTransaction)
	add("GET /feed/accounts", func(r *http.Request) (any, error) {
		return s.one(r.Context(), `select json_build_object('accounts',coalesce(json_agg(a order by id),'[]')) from finance_accounts a where scope in ('business','mixed')`)
	})
	add("GET /feed/transactions", s.transactions)
	add("GET /feed/transactions/{id}", s.detail)
	add("GET /assistant/tools", func(*http.Request) (any, error) { return sdk.AssistantToolsResponse{Tools: tools()}, nil })
	const feed = "finance:read_business_feed"
	scopes := map[string]string{"GET /feed/accounts": feed, "GET /feed/transactions": feed, "GET /feed/transactions/{id}": feed}
	for _, tool := range tools() {
		add(tool.PreviewEndpoint, s.tool(tool, false))
		add(tool.Endpoint, s.tool(tool, true))
		scopes[tool.Endpoint] = tool.RequiredScope
	}
	return sdk.RequireModuleEd25519(keys, "core.finance", sdk.ServiceRoutes(mux, scopes))
}

func (s Server) widget(r *http.Request) (any, error) {
	var accounts, alerts int
	err := s.Pool.QueryRow(r.Context(), `select (select count(*) from finance_accounts where not archived),count(*) from finance_connections where status<>'active'`).Scan(&accounts, &alerts)
	w := sdk.ModuleWidget{ModuleID: "core.finance", Title: "Finance Hub", Icon: "wallet", Status: "ok", Summary: fmt.Sprintf("%d accounts", accounts), UpdatedAt: time.Now().UTC(), ActionPath: "/m/core.finance/ui/", ActionLabel: "Open Finance"}
	if alerts > 0 {
		w.Status = "warning"
		w.StatusText = fmt.Sprintf("%d connections require attention", alerts)
	}
	return w, err
}

func (s Server) search(r *http.Request) (any, error) {
	q := r.URL.Query().Get("q")
	rows, err := s.Pool.Query(r.Context(), `select id,coalesce(nullif(normalized_merchant,''),counterparty_name,''),purpose,booking_date from finance_transactions where `+match+` order by booking_date desc,id limit 20`, sdk.LikePattern(q))
	if err != nil {
		return nil, err
	}
	hits, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sdk.SearchResult, error) {
		hit := sdk.SearchResult{ModuleID: "core.finance", Score: 1}
		err := row.Scan(&hit.ItemID, &hit.Title, &hit.Snippet, &hit.Timestamp)
		hit.DeepLink = "/m/core.finance/ui/?tx=" + hit.ItemID
		return hit, err
	})
	return sdk.SearchResponse{Query: q, Results: hits}, err
}
