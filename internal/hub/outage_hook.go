package hub

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/outages"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// The webhook for alerts of a monitoring service, which go in the RAG INFRA line (fork
// addition). It is on the hub's own port, and if wanted on an HTTPS port that has nothing else,
// which can be opened to the internet without opening the hub.

const (
	hookKey      = "outage-hook"
	hookStateKey = "outage-hook-state"
	hookPath     = "/api/beszel/hooks/"
	hookMaxBody  = 256 << 10
	hookPerMin   = 120
)

type hookSettings struct {
	Enabled bool   `json:"enabled"`
	Token   string `json:"token"`
	Port    int    `json:"port"` // of HTTPS, 0 when off
	Host    string `json:"host"` // name for a certificate of Let's Encrypt; else it is self-signed
}

type outageHook struct {
	mu     sync.Mutex // one change of the state at a time
	minute int64
	count  int

	serverMu sync.Mutex
	server   *http.Server
	serves   hookSettings
	problem  string
}

func (h *Hub) hookSettings() (st hookSettings) {
	h.setting(hookKey, &st)
	return st
}

func (h *Hub) hookNotices(now time.Time) []outages.Notice {
	if !h.hookSettings().Enabled {
		return nil
	}
	var s outages.Hook
	h.setting(hookStateKey, &s)
	return s.Notices(now, h.outageSettings().keep())
}

// takeAlert takes an alert, on either port.
func (h *Hub) takeAlert(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, problem string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": problem == "", "message": problem})
	}
	st := h.hookSettings()
	token, isHook := strings.CutPrefix(r.URL.Path, hookPath)
	if !isHook || !st.Enabled || st.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(st.Token)) != 1 {
		answer(http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		answer(http.StatusMethodNotAllowed, "send alerts with POST")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hookMaxBody))
	if err != nil {
		answer(http.StatusRequestEntityTooLarge, "too large")
		return
	}
	now := time.Now()
	alert, err := outages.ParseAlert(body, now)
	if err != nil {
		answer(http.StatusBadRequest, err.Error())
		return
	}
	k := &h.hook
	k.mu.Lock()
	defer k.mu.Unlock()
	if m := now.Unix() / 60; m != k.minute {
		k.minute, k.count = m, 0
	}
	if k.count++; k.count > hookPerMin {
		answer(http.StatusTooManyRequests, "too many alerts")
		return
	}
	var s outages.Hook
	h.setting(hookStateKey, &s)
	s.Add(alert)
	if err := h.saveSetting(hookStateKey, s); err != nil {
		slog.Error("Webhook", "err", err)
		answer(http.StatusInternalServerError, "it couldn't be saved")
		return
	}
	answer(http.StatusOK, "")
}

var hookHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

// hookSettingsRoute handles GET and PUT /api/beszel/outages/hook, for admins: the address is a secret.
func (h *Hub) hookSettingsRoute(e *core.RequestEvent) error {
	st := h.hookSettings()
	if e.Request.Method == http.MethodPut {
		body := struct {
			hookSettings
			Renew bool `json:"renew"`
		}{hookSettings: st}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("Invalid request", err)
		}
		next := body.hookSettings
		next.Token = st.Token
		if next.Token == "" || body.Renew {
			next.Token = rand.Text()
		}
		if next.Port < 0 || next.Port > 65535 {
			return e.BadRequestError("The port has to be 1 to 65535, or 0 for no HTTPS", nil)
		}
		next.Host = strings.ToLower(strings.TrimSpace(next.Host))
		if next.Host != "" && !hookHost.MatchString(next.Host) {
			return e.BadRequestError("The host name has to be like alerts.example.com, without https:// or a port", nil)
		}
		if err := h.saveSetting(hookKey, next); err != nil {
			return err
		}
		st = next
		h.serveHook(st)
	}
	var s outages.Hook
	h.setting(hookStateKey, &s)
	h.hook.serverMu.Lock()
	problem := h.hook.problem
	h.hook.serverMu.Unlock()
	path := ""
	if st.Token != "" {
		path = hookPath + st.Token
	}
	return e.JSON(http.StatusOK, map[string]any{"enabled": st.Enabled, "path": path, "port": st.Port, "host": st.Host,
		"problem": problem, "last": s.Last, "count": s.Count})
}

// serveHook starts, changes or stops the HTTPS port.
func (h *Hub) serveHook(st hookSettings) {
	k := &h.hook
	k.serverMu.Lock()
	defer k.serverMu.Unlock()
	if !st.Enabled {
		st.Port = 0
	}
	if k.serves.Port == st.Port && k.serves.Host == st.Host && k.problem == "" {
		return
	}
	if k.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = k.server.Shutdown(ctx)
		cancel()
		_ = k.server.Close()
		k.server = nil
	}
	k.serves, k.problem = st, ""
	if st.Port == 0 {
		return
	}
	conf, err := hookTLS(filepath.Join(h.DataDir(), "webhook-certs"), st.Host)
	if err == nil {
		var ln net.Listener
		if ln, err = net.Listen("tcp", ":"+strconv.Itoa(st.Port)); err == nil {
			srv := &http.Server{Handler: http.HandlerFunc(h.takeAlert), ReadTimeout: 20 * time.Second, WriteTimeout: 20 * time.Second,
				IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug)}
			k.server = srv
			go func() {
				if err := srv.Serve(tls.NewListener(ln, conf)); err != nil && !errors.Is(err, http.ErrServerClosed) {
					slog.Error("Webhook", "err", err)
				}
			}()
			return
		}
	}
	slog.Error("Webhook", "err", err)
	k.problem = fmt.Sprintf("HTTPS on port %d doesn't work: %v", st.Port, err)
}

func (h *Hub) stopHook() {
	h.hook.serverMu.Lock()
	defer h.hook.serverMu.Unlock()
	if h.hook.server != nil {
		_ = h.hook.server.Close()
		h.hook.server = nil
	}
}

// hookTLS has a certificate of Let's Encrypt for a host name, which it asks for at the first
// connection to that name, and one of its own for the rest.
func hookTLS(dir, host string) (*tls.Config, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	own, err := ownCertificate(filepath.Join(dir, "self-signed.pem"))
	if err != nil {
		return nil, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}, Certificates: []tls.Certificate{*own}}
	if host == "" {
		return conf, nil
	}
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(dir), HostPolicy: autocert.HostWhitelist(host)}
	conf.NextProtos = append(conf.NextProtos, acme.ALPNProto)
	conf.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if !strings.EqualFold(strings.TrimSuffix(hello.ServerName, "."), host) {
			return own, nil
		}
		cert, err := m.GetCertificate(hello)
		if err != nil {
			slog.Warn("Webhook certificate", "host", host, "err", err)
		}
		return cert, err
	}
	return conf, nil
}

func ownCertificate(path string) (*tls.Certificate, error) {
	if data, err := os.ReadFile(path); err == nil {
		if c, err := tls.X509KeyPair(data, data); err == nil {
			return &c, nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "songololo"
	}
	now := time.Now()
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Songololo webhook"}, DNSNames: []string{name},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDer, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDer})...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair(data, data)
	return &c, err
}
