//go:build darwin || linux

package agent

import (
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGatewayCONNECT(t *testing.T) {
	const target = "db.internal.invalid:5432"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != target || r.RequestURI != target {
			t.Errorf("unexpected request %s %q %q", r.Method, r.Host, r.RequestURI)
			w.WriteHeader(400)
			return
		}
		if r.Header.Get("Proxy-Authorization") != "Bearer test-token" {
			w.WriteHeader(407)
			return
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\nhello ")
		body, err := io.ReadAll(c)
		if err != nil {
			t.Error(err)
			return
		}
		c.Write(body)
	}))
	defer server.Close()
	gw, err := parseGateway(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := gw.dial(target); err == nil {
		c.Close()
		t.Fatal("accepted untrusted certificate")
	}
	gw.tlsConfig.RootCAs = x509.NewCertPool()
	gw.tlsConfig.RootCAs.AddCert(server.Certificate())
	if _, err := gw.dial(target); err == nil || !strings.Contains(err.Error(), "407") {
		t.Fatalf("expected 407, got %v", err)
	}
	gw.token = "test-token"
	c, err := gw.dial(target)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, "world")
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(c)
	if err != nil || string(body) != "hello world" {
		t.Fatalf("got %q %v", body, err)
	}
}

func TestGatewayConfig(t *testing.T) {
	for _, raw := range []string{"", "http://example.com", "https://user:secret@example.com", "https://example.com/api", "https://example.com:65536", "https://example.com?secret"} {
		if _, err := parseGateway(raw, "secret"); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe gateway %q: %v", raw, err)
		}
	}
	gw, err := parseGateway("https://gateway.example", "")
	if err != nil || gw.address != "gateway.example:443" {
		t.Fatalf("gateway %q: %v", gw.address, err)
	}
}

func TestChangedRoute(t *testing.T) {
	t.Setenv("ADB_AGENT_GATEWAY", "https://gateway.example")
	t.Setenv("ADB_AGENT_GATEWAY_TOKEN", "")
	t.Setenv("ADB_AGENT_PORT", "15432")
	t.Setenv("ADB_AGENT_TARGET", "db.internal:5432")
	route := " forward=127.0.0.1:15432 -> db.internal:5432\n"
	if _, err := checkRoute("running pid=1" + route); err == nil {
		t.Fatal("reused direct connection")
	}
	if _, err := checkRoute("running pid=1 gateway=https://gateway.example:443" + route); err != nil {
		t.Fatal(err)
	}
}
