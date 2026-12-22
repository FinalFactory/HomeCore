package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/accounting"
	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/einvoice"
	"github.com/homecore/homecore/modules/accounting/internal/ingest"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/redactor"
	"github.com/homecore/homecore/modules/accounting/internal/ui"
	"github.com/homecore/homecore/modules/accounting/internal/z3"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduleui"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Server struct{ ingest.Service }

func write(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, e error) {
	code, msg := 400, "Eingabe oder Zuordnung prüfen"
	var pg *pgconn.PgError
	if errors.As(e, &pg) {
		switch {
		case strings.HasPrefix(pg.Message, "GoBD"):
			msg = pg.Message
		case pg.Code == "23505":
			code, msg = 409, "Eintrag bereits vorhanden"
		}
	}
	if errors.Is(e, pgx.ErrNoRows) {
		code, msg = 404, "Eintrag nicht vorhanden"
	}
	log.Printf("accounting: %v", e)
	http.Error(w, msg, code)
}

func (s Server) Routes(keys *sdk.PublicKeyProvider) http.Handler {
	m := http.NewServeMux()
	moduleui.Mount(m, ui.Assets)
	s.assistant(m)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.DB.Ping(r.Context()) != nil {
			http.Error(w, "database", 503)
			return
		}
		fmt.Fprint(w, "ok")
	})
	m.HandleFunc("GET /documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, n, mimeType, e := s.Vault.Fetch(r.Context(), s.DB, r.PathValue("id"))
		if e != nil {
			fail(w, e)
			return
		}
		disp := "attachment"
		if mimeType == "application/pdf" && r.URL.Query().Has("preview") {
			disp = "inline"
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": n}))
		w.Header().Set("Content-Type", mimeType)
		w.Write(b)
	})
	m.HandleFunc("GET /export/z3", s.export)
	m.HandleFunc("GET /verfahrensdokumentation", s.procedure)
	for _, pattern := range []string{"GET /state", "GET /widget", "GET /search", "GET /reports", "GET /integrity/verify", "GET /pseudonyms/resolve", "GET /mail/accounts",
		"POST /acknowledge", "POST /settings", "POST /regimes", "POST /entities", "POST /bookings", "POST /bookings/{id}/correct", "POST /documents", "POST /assets", "POST /locks", "POST /audit", "POST /sync", "POST /invoices", "POST /invoices/{id}/issue", "POST /invoices/{id}/cancel", "POST /invoices/{id}/send"} {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			data, e := s.handle(w, r, pattern)
			if e != nil {
				fail(w, e)
				return
			}
			write(w, data)
		})
	}
	return sdk.RequireModuleEd25519(keys, "core.accounting", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		path := r.URL.Path
		if path != "/healthz" {
			c := sdk.ClaimsFromContext(r.Context())
			if c == nil || !c.IsAdmin() || c.Subject == "" || c.ModuleID != "core" && (c.ModuleID != "core.assistant" || !strings.HasPrefix(path, "/assistant/") || r.Method != "POST") {
				http.Error(w, "forbidden", 403)
				return
			}
			if path != "/state" && path != "/acknowledge" && path != "/assistant/tools" && path != "/ui" && !strings.HasPrefix(path, "/ui/") {
				var accepted bool
				if e := s.DB.QueryRow(r.Context(), "select disclaimer_accepted_at is not null from acc.settings").Scan(&accepted); e != nil || !accepted {
					http.Error(w, "Hinweis bestätigen", 403)
					return
				}
			}
		}
		m.ServeHTTP(w, r)
	}))
}

func year(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("year"))
	if n == 0 {
		n = time.Now().Year()
	}
	return n
}

func (s Server) handle(w http.ResponseWriter, r *http.Request, route string) (any, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	actor := sdk.ClaimsFromContext(ctx).Subject
	y := year(r)
	if y < 1900 || y > 9998 {
		return nil, bad
	}
	read := func(v any) error { return sdk.DecodeJSON(w, r, 1<<20, v) }
	switch route {
	case "GET /state":
		return s.state(ctx, y)
	case "GET /widget":
		widget := sdk.ModuleWidget{ModuleID: "core.accounting", Title: "Accounting", Icon: "landmark", Status: "ok", UpdatedAt: time.Now(), ActionPath: "/m/core.accounting/ui/", ActionLabel: "Buchhaltung öffnen"}
		e := s.DB.QueryRow(ctx, "select count(*)||' offene Prüfhinweise' from acc.audit_findings where status='open'").Scan(&widget.Summary)
		return widget, e
	case "GET /search":
		query := r.URL.Query().Get("q")
		results, e := db.List[sdk.SearchResult](ctx, s.DB, `select jsonb_build_object('module_id','core.accounting','item_id',b.id,'title',description,'subtitle',payment_date,'deep_link','/m/core.accounting/ui/?view=book&id='||b.id,'timestamp',created_at) from acc.bookings b where description ilike '%'||$1||'%' and `+ledger.Active+" order by created_at desc limit 25", query)
		return sdk.SearchResponse{Query: query, Results: results}, e
	case "GET /mail/accounts":
		return s.MailAccounts(ctx)
	case "GET /pseudonyms/resolve":
		f, e := redactor.Load(ctx, s.DB)
		if e != nil {
			return nil, e
		}
		return f.Names, nil
	case "GET /reports":
		q, _ := strconv.Atoi(r.URL.Query().Get("quarter"))
		return ledger.Report(ctx, s.DB, y, q)
	case "GET /integrity/verify":
		h, e := ledger.Verify(ctx, s.DB, s.Vault)
		return map[string]any{"valid": e == nil, "hash": h}, nil
	case "POST /acknowledge":
		_, e := s.DB.Exec(ctx, "update acc.settings set disclaimer_accepted_at=coalesce(disclaimer_accepted_at,now())")
		return true, e
	case "POST /sync":
		return true, s.Sync(ctx, time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC))
	case "POST /audit":
		return true, audit.Run(ctx, s.DB)
	case "POST /documents":
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		b, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		id, e := s.Document(ctx, b, r.URL.Query().Get("name"), "")
		if e == nil {
			e = audit.Run(ctx, s.DB)
		}
		return id, e
	case "POST /locks":
		var a struct{ Period string }
		if e := read(&a); e != nil {
			return nil, e
		}
		return true, ledger.Lock(ctx, s.DB, s.Vault, a.Period, actor)
	case "POST /invoices":
		var d einvoice.Draft
		if e := read(&d); e != nil {
			return nil, e
		}
		return d.Create(ctx, s.DB)
	case "POST /invoices/{id}/issue", "POST /invoices/{id}/cancel":
		event, e := einvoice.Issue(ctx, s.DB, s.Vault, id, actor, strings.HasSuffix(route, "cancel"))
		if e == nil {
			s.Publish(sdk.SubjectAccountingInvoiceIssued, event)
		}
		return event, e
	case "POST /invoices/{id}/send":
		return true, s.Send(ctx, id, actor)
	case "POST /bookings", "POST /bookings/{id}/correct":
		var b ledger.Booking
		if e := read(&b); e != nil {
			return nil, e
		}
		if b.Net <= 0 {
			return nil, bad
		}
		var out ledger.Booking
		var e error
		if id != "" {
			out, e = ledger.CorrectBooking(ctx, s.DB, id, actor, b)
		} else {
			e = db.Serial(ctx, s.DB, func(t pgx.Tx) error {
				b.Tx, b.Snapshot = "", nil
				if b.ID != "" {
					draft, e := ledger.Get(ctx, t, b.ID)
					if e != nil || draft.Entry != "draft" {
						return bad
					}
					b.CopyFinance(draft)
					if b.Doc == "" {
						b.Doc = draft.Doc
					}
					if _, e = t.Exec(ctx, "delete from acc.bookings where id=$1", b.ID); e != nil {
						return e
					}
				}
				var err error
				out, err = ledger.Record(ctx, t, b, actor, "posted", "")
				if err != nil {
					return err
				}
				return db.Log(ctx, t, actor, "post", "booking", out.ID, out)
			})
		}
		if e != nil {
			return nil, e
		}
		s.Publish(sdk.SubjectAccountingBookingPosted, sdk.AccountingBookingEvent{BookingID: out.ID, TransactionID: out.Tx, BookingDate: out.Payment, AmountCents: out.Gross, Currency: "EUR", Status: out.Entry})
		if e = audit.Run(ctx, s.DB); e != nil {
			log.Print(e)
		}
		return out, nil
	}
	var raw json.RawMessage
	if e := read(&raw); e != nil {
		return nil, e
	}
	return s.configure(ctx, actor, route, raw)
}

func (s Server) state(ctx context.Context, y int) (map[string]any, error) {
	out := map[string]any{"disclaimer": accounting.Disclaimer}
	var accepted bool
	if e := s.DB.QueryRow(ctx, "select disclaimer_accepted_at is not null from acc.settings").Scan(&accepted); e != nil || !accepted {
		return out, e
	}
	for k, query := range map[string]string{"settings": "select * from acc.settings", "entities": "select * from acc.entities order by name", "regimes": "select * from acc.tax_regimes order by effective_from desc", "locks": "select * from acc.period_locks order by seq desc", "invoices": "select id,invoice_number,status,entity_id,service_date,lines_json,cancels_invoice_id,zugferd_doc_id,xrechnung_doc_id,sent_via_mail_at,buyer_snapshot->>'Name' as buyer_name from acc.outgoing_invoices order by created_at desc", "assets": "select * from acc.assets", "findings": "select * from acc.audit_findings where status='open' order by severity,created_at desc", "documents": "select id,original_filename,format,sha256 from acc.documents order by archived_at desc", "bookings": "select b.*,(" + ledger.Active + ") active from acc.bookings b order by journal_seq desc,created_at desc"} {
		rows, e := db.List[json.RawMessage](ctx, s.DB, "select to_jsonb(x) from ("+query+") x")
		if e != nil {
			return nil, e
		}
		out[k] = rows
	}
	date := time.Now().Format(time.DateOnly)
	reg, _, e := ledger.Resolve(ctx, s.DB, date, date, 0)
	if e != nil {
		return nil, e
	}
	out["regime"] = reg
	meter, e := ledger.Meter(ctx, s.DB, y, fmt.Sprintf("%d-12-31", y))
	out["meter"] = meter
	return out, e
}

func (s Server) doc(ctx context.Context) (string, error) {
	var modules []string
	for _, service := range []struct{ name, url string }{{"core.mail", s.Mail}, {"core.finance", s.Finance}} {
		state := "nicht erreichbar"
		if service.url != "" {
			c := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			if res, e := c.Get(service.url + "/healthz"); e == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					state = "aktiv"
				}
			}
		}
		modules = append(modules, service.name+" ("+state+")")
	}
	return z3.Procedure(ctx, s.DB, s.Vault, strings.Join(modules, ", "))
}

func (s Server) procedure(w http.ResponseWriter, r *http.Request) {
	doc, e := s.doc(r.Context())
	if e != nil {
		fail(w, e)
		return
	}
	if r.URL.Query().Get("format") == "html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><meta charset=utf-8><title>Verfahrensdokumentation</title><pre style='white-space:pre-wrap;font:16px/1.6 sans-serif'>"+html.EscapeString(doc)+"</pre>")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=Verfahrensdokumentation.md")
	fmt.Fprint(w, doc)
}

func (s Server) export(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	y := year(r)
	doc, e := s.doc(ctx)
	if e != nil {
		fail(w, e)
		return
	}
	f, e := os.CreateTemp("", "accounting-*.zip")
	if e != nil {
		fail(w, e)
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	e = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(t pgx.Tx) error { return z3.Export(ctx, t, s.Vault, y, doc, io.MultiWriter(f, h)) })
	if e != nil {
		fail(w, e)
		return
	}
	w.Header().Set("X-HomeCore-Z3-SHA256", fmt.Sprintf("%x", h.Sum(nil)))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=Z3-%d.zip", y))
	http.ServeContent(w, r, "z3.zip", time.Time{}, f)
}
