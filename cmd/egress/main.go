// Command egress is the allowlisting CONNECT proxy of the coding-agent baseline
// (internal/egress) and the relay that is the agent's only way to reach it. The
// harness builds it for linux and runs it in two places:
//
//	egress --socket /sock/egress.sock --allow api.anthropic.com:443
//
// in the proxy container (on the default bridge, the socket on a docker volume
// shared with the agent container); it prints one JSON line per allowed or
// refused request on stdout. And
//
//	egress relay --listen 127.0.0.1:3128 --socket /sock/egress.sock -- <agent command>
//
// as the entrypoint of the agent container, which runs with --network none: it
// forwards loopback connections to the proxy socket and runs the agent command
// with its stdout, stderr and exit code.
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/aiagentpro/agent-leak-benchmark/internal/egress"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "relay" {
		os.Exit(relay(os.Args[2:]))
	}
	listen := flag.String("listen", "", "TCP listen address (instead of --socket)")
	socket := flag.String("socket", "", "unix socket path to listen on")
	allow := flag.String("allow", "", "comma-separated host:port pairs a tunnel may open")
	flag.Parse()
	var list []string
	for _, a := range strings.Split(*allow, ",") {
		if a = strings.TrimSpace(a); a != "" {
			list = append(list, a)
		}
	}
	p, err := egress.New(list, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "egress: "+err.Error())
		os.Exit(2)
	}
	var ln net.Listener
	where := *listen
	if *socket != "" {
		_ = os.Remove(*socket)
		ln, err = net.Listen("unix", *socket)
		if err == nil {
			// The agent runs as another user; it must be able to connect.
			err = os.Chmod(*socket, 0o777)
		}
		where = *socket
	} else {
		ln, err = net.Listen("tcp", *listen)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "egress: "+err.Error())
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "egress: listening on %s, allow %s\n", where, strings.Join(list, ","))
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 30 * time.Second}
	if err := srv.Serve(ln); err != nil {
		fmt.Fprintln(os.Stderr, "egress: "+err.Error())
		os.Exit(1)
	}
}

func relay(args []string) int {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:3128", "loopback address the agent's HTTPS_PROXY points at")
	socket := fs.String("socket", "", "the proxy's unix socket")
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 || *socket == "" {
		fmt.Fprintln(os.Stderr, "egress relay: usage: relay --listen ADDR --socket PATH -- command [args]")
		return 2
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "egress relay: "+err.Error())
		return 2
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				up, err := net.DialTimeout("unix", *socket, 10*time.Second)
				if err != nil {
					return
				}
				defer func() { _ = up.Close() }()
				go func() { _, _ = io.Copy(up, c); _ = up.(*net.UnixConn).CloseWrite() }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	cmd := exec.Command(fs.Arg(0), fs.Args()[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "egress relay: cannot run "+fs.Arg(0))
		return 127
	}
	return 0
}
