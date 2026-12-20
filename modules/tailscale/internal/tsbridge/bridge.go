package tsbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/homecore/homecore/modules/tailscale/internal/ui"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduleui"
	"tailscale.com/tsnet"
)

type Status struct {
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
}

type Bridge struct {
	proxy  http.Handler
	listen func(context.Context, string) (net.Listener, string, io.Closer, error)
	mu     sync.Mutex
	status Status
	cancel context.CancelFunc
	done   chan struct{}
}

func New(coreURL, dir string) (*Bridge, error) {
	target, err := url.Parse(coreURL)
	if err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, errors.New("invalid HOMECORE_CORE_URL")
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.SetXForwarded()
	}}
	return &Bridge{proxy: proxy, status: Status{State: "standby"}, listen: func(ctx context.Context, key string) (net.Listener, string, io.Closer, error) {
		node := &tsnet.Server{Dir: dir, Hostname: "homecore", AuthKey: key, Logf: func(string, ...any) {}, UserLogf: func(string, ...any) {}}
		status, err := node.Up(ctx)
		if err != nil {
			node.Close()
			return nil, "", nil, err
		}
		if len(status.CertDomains) == 0 {
			node.Close()
			return nil, "", nil, errors.New("enable tailnet HTTPS")
		}
		ln, err := node.ListenTLS("tcp", ":443")
		if err != nil {
			node.Close()
			return nil, "", nil, err
		}
		return ln, "https://" + status.CertDomains[0], node, nil
	}}, nil
}

func (b *Bridge) Status() Status { b.mu.Lock(); defer b.mu.Unlock(); return b.status }

// Only one node may use the state directory, including during shutdown.
func (b *Bridge) Configure(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("auth_key required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		return errors.New("disconnect the current node first")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.done = make(chan struct{})
	b.status = Status{State: "connecting"}
	go b.serve(ctx, key)
	return nil
}

func (b *Bridge) serve(ctx context.Context, key string) {
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.status = Status{State: "error"}
		if ctx.Err() != nil {
			b.status.State = "standby"
		}
		b.cancel()
		b.cancel = nil
		close(b.done)
	}()
	startup, cancel := context.WithTimeout(ctx, 90*time.Second)
	ln, address, node, err := b.listen(startup, key)
	cancel()
	if err != nil {
		return
	}
	defer node.Close()
	defer ln.Close()
	if ctx.Err() != nil {
		return
	}
	server := &http.Server{Handler: b.proxy, ReadHeaderTimeout: 10 * time.Second}
	b.mu.Lock()
	b.status = Status{State: "connected", URL: address}
	b.mu.Unlock()
	drained := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(drained)
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	})
	_ = server.Serve(ln)
	if !stop() {
		<-drained
	}
}

func (b *Bridge) Disconnect() {
	b.mu.Lock()
	if b.cancel == nil {
		b.status = Status{State: "standby"}
		b.mu.Unlock()
		return
	}
	b.cancel()
	done := b.done
	b.mu.Unlock()
	<-done
}

func (b *Bridge) Routes(keys *sdk.PublicKeyProvider) http.Handler {
	mux := http.NewServeMux()
	moduleui.Mount(mux, ui.Assets)
	mux.HandleFunc("GET /widget", b.widget)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	status := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(b.Status())
	}
	mux.HandleFunc("GET /status", status)
	mux.HandleFunc("POST /configure", func(w http.ResponseWriter, r *http.Request) {
		if claims := sdk.ClaimsFromContext(r.Context()); claims == nil || !claims.IsAdmin() {
			http.Error(w, "admin required", 403)
			return
		}
		var input struct {
			AuthKey string `json:"auth_key"`
		}
		if sdk.DecodeJSON(w, r, 4096, &input) != nil || strings.TrimSpace(input.AuthKey) == "" {
			http.Error(w, "auth_key required", 400)
			return
		}
		if err := b.Configure(input.AuthKey); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		status(w, r)
	})
	mux.HandleFunc("POST /disconnect", func(w http.ResponseWriter, r *http.Request) {
		if claims := sdk.ClaimsFromContext(r.Context()); claims == nil || !claims.IsAdmin() {
			http.Error(w, "admin required", 403)
			return
		}
		b.Disconnect()
		status(w, r)
	})
	return sdk.RequireModuleEd25519(keys, "core.tailscale", mux)
}
