//go:build darwin || linux

package agent

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type stream interface {
	net.Conn
	CloseWrite() error
}

type gateway struct {
	address   string
	token     string
	tlsConfig *tls.Config
}

func parseGateway(raw, token string) (gateway, error) {
	if raw == "" && token == "" {
		return gateway{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasSuffix(u.Host, ":") {
		return gateway{}, errors.New("ADB_AGENT_GATEWAY must be https://host[:port]")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return gateway{}, errors.New("invalid gateway port")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return gateway{}, errors.New("invalid ADB_AGENT_GATEWAY_TOKEN")
	}
	return gateway{net.JoinHostPort(u.Hostname(), port), token, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}}, nil
}

// Keep bytes received alongside the CONNECT headers (e.g. a server greeting).
type tunnel struct {
	*tls.Conn
	reader *bufio.Reader
}

func (t *tunnel) Read(p []byte) (int, error) { return t.reader.Read(p) }

func (g gateway) dial(target string) (stream, error) {
	d := net.Dialer{Deadline: time.Now().Add(10 * time.Second)}
	if g.address == "" {
		c, err := d.Dial("tcp", target)
		if err != nil {
			return nil, err
		}
		return c.(*net.TCPConn), nil
	}
	c, err := tls.DialWithDialer(&d, "tcp", g.address, g.tlsConfig)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(d.Deadline)
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if g.token != "" {
		req.Header.Set("Proxy-Authorization", "Bearer "+g.token)
	}
	if err = req.Write(c); err != nil {
		c.Close()
		return nil, err
	}
	limited := &io.LimitedReader{R: c, N: 64 << 10}
	br := bufio.NewReader(limited)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		c.Close()
		return nil, errors.New("invalid gateway CONNECT response")
	}
	if resp.StatusCode/100 != 2 {
		c.Close()
		return nil, fmt.Errorf("gateway CONNECT failed (HTTP %d)", resp.StatusCode)
	}
	limited.N = 1<<63 - 1
	c.SetDeadline(time.Time{})
	return &tunnel{c, br}, nil
}
