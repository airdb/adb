//go:build darwin || linux

package agent

import (
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
)

func listenForward(port, target string) (net.Listener, error) {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid ADB_AGENT_PORT %q", port)
	}
	host, p, err := net.SplitHostPort(target)
	dst, parseErr := strconv.ParseUint(p, 10, 16)
	if err != nil || host == "" || strings.ContainsAny(host, " /?#@\\\r\n\t") || parseErr != nil || dst == 0 {
		return nil, fmt.Errorf("ADB_AGENT_TARGET must be host:port")
	}
	return net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", n))
}

func (g gateway) forward(ln net.Listener, target string, logger *log.Logger) {
	for {
		local, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer local.Close()
			remote, err := g.dial(target)
			if err != nil {
				logger.Printf("connect: %v", err)
				return
			}
			defer remote.Close()
			done := make(chan struct{})
			go func() {
				io.Copy(remote, local)
				remote.CloseWrite()
				close(done)
			}()
			io.Copy(local, remote)
			local.(*net.TCPConn).CloseWrite()
			<-done
		}()
	}
}
