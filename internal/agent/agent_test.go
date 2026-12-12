//go:build darwin || linux

package agent

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestAgentForward(t *testing.T) {
	dst, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	go func() {
		c, err := dst.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		data, _ := io.ReadAll(c)
		c.Write(append([]byte("reply "), data...))
	}()
	t.Setenv("ADB_AGENT_GATEWAY", "")
	t.Setenv("ADB_AGENT_GATEWAY_TOKEN", "")
	t.Setenv("ADB_AGENT_PORT", "0")
	t.Setenv("ADB_AGENT_TARGET", dst.Addr().String())
	a := Agent{Dir: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, io.Discard) }()
	var status string
	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("unexpected exit: %v", err)
		default:
		}
		status, err = a.Ping()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, err := a.Start(); err != nil || got != status {
		t.Fatalf("reuse: %q %v", got, err)
	}
	if err := a.Run(ctx, io.Discard); err == nil {
		t.Fatal("duplicate agent accepted")
	}
	_, route, ok := strings.Cut(status, "forward=")
	if !ok {
		t.Fatal(status)
	}
	addr, _, _ := strings.Cut(route, " ")
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	io.WriteString(c, "hello")
	c.(*net.TCPConn).CloseWrite()
	data, err := io.ReadAll(c)
	if err != nil || string(data) != "reply hello" {
		t.Fatalf("response %q: %v", data, err)
	}
	if err := a.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("agent did not stop")
	}
	if _, err := a.Ping(); err == nil {
		t.Fatal("still running")
	}
}

func TestInvalidForward(t *testing.T) {
	for _, tc := range [][2]string{{"", "host:80"}, {"80", ""}, {"65536", "host:80"}, {"80", ":80"}, {"80", "host:0"}} {
		if ln, err := listenForward(tc[0], tc[1]); err == nil {
			ln.Close()
			t.Errorf("accepted %v", tc)
		}
	}
}
