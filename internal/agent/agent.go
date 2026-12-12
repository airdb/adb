//go:build darwin || linux

package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Agent struct {
	Dir string
}

func (a Agent) socket() string { return filepath.Join(a.Dir, "agent.sock") }

func (a Agent) request(action string) (string, error) {
	c, err := net.DialTimeout("unix", a.socket(), time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, err = fmt.Fprintln(c, action); err != nil {
		return "", err
	}
	return bufio.NewReader(c).ReadString('\n')
}

func (a Agent) Ping() (string, error) { return a.request("ping") }

func (a Agent) Stop() error {
	_, err := a.request("stop")
	return err
}

func configuredGateway() (gateway, error) {
	return parseGateway(os.Getenv("ADB_AGENT_GATEWAY"), os.Getenv("ADB_AGENT_GATEWAY_TOKEN"))
}

// A running process keeps the route it was launched with.
func checkRoute(status string) (string, error) {
	gw, err := configuredGateway()
	if err != nil {
		return "", err
	}
	_, tail, via := strings.Cut(status, " gateway=https://")
	address, _, _ := strings.Cut(tail, " ")
	port, target := os.Getenv("ADB_AGENT_PORT"), os.Getenv("ADB_AGENT_TARGET")
	_, route, forwarding := strings.Cut(strings.TrimSpace(status), " forward=")
	local, remote, _ := strings.Cut(route, " -> ")
	if via != (gw.address != "") || address != gw.address || forwarding != (port != "" || target != "" || via) || remote != target || (forwarding && port != "0" && local != "127.0.0.1:"+port) {
		return "", errors.New("agent route changed, run adb agent stop then adb agent start")
	}
	return status, nil
}

func (a Agent) Start() (string, error) {
	if status, err := a.Ping(); err == nil {
		return checkRoute(status)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	logs := filepath.Join(a.Dir, "agent-logs")
	if err = os.MkdirAll(logs, 0700); err != nil {
		return "", err
	}
	// Serialize concurrent launchers and recheck after the first one is ready.
	startup, err := os.OpenFile(filepath.Join(a.Dir, "start.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer startup.Close()
	if err = syscall.Flock(int(startup.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	if status, err := a.Ping(); err == nil {
		return checkRoute(status)
	}
	f, err := os.CreateTemp(logs, "*.log")
	if err != nil {
		return "", err
	}
	defer f.Close()
	cmd := exec.Command(exe, "agent", "run", f.Name())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr = f
	if err = cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timeout := time.NewTimer(4 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-done:
			if status, err := a.Ping(); err == nil {
				return checkRoute(status)
			}
			return "", fmt.Errorf("agent exited during startup, see %s", f.Name())
		case <-timeout.C:
			return "", fmt.Errorf("agent startup timed out, see %s", f.Name())
		case <-time.After(25 * time.Millisecond):
			if status, err := a.Ping(); err == nil {
				return checkRoute(status)
			}
		}
	}
}

func (a Agent) Run(ctx context.Context, out io.Writer) error {
	if err := os.MkdirAll(a.Dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(a.Dir, "agent.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock agent: %w", err)
	}
	// Only the lock owner may remove a socket left behind after a crash.
	if info, err := os.Lstat(a.socket()); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(a.socket()); err != nil {
			return err
		}
	}
	logger := log.New(out, "", log.LstdFlags)
	status := fmt.Sprintf("running pid=%d", os.Getpid())
	port, target := os.Getenv("ADB_AGENT_PORT"), os.Getenv("ADB_AGENT_TARGET")
	gw, err := configuredGateway()
	if err != nil {
		return err
	}
	if gw.address != "" {
		status += " gateway=https://" + gw.address
	}
	if port != "" || target != "" || gw.address != "" {
		tcp, err := listenForward(port, target)
		if err != nil {
			return err
		}
		defer tcp.Close()
		status += fmt.Sprintf(" forward=%s -> %s", tcp.Addr(), target)
		go gw.forward(tcp, target, logger)
	}
	ln, err := net.Listen("unix", a.socket())
	if err != nil {
		return err
	}
	defer ln.Close()
	closeOnCancel := context.AfterFunc(ctx, func() { ln.Close() })
	defer closeOnCancel()
	logger.Print(status)
	defer logger.Print("stopped")
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		c.SetDeadline(time.Now().Add(time.Second))
		line, _ := bufio.NewReader(c).ReadString('\n')
		switch line {
		case "ping\n":
			fmt.Fprintln(c, status)
		case "stop\n":
			ln.Close()
			fmt.Fprintln(c, "stopped")
			c.Close()
			return nil
		}
		c.Close()
	}
}
