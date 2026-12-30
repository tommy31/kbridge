package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"kbridge/internal/ui"
)

// uiShutdown bounds how long the interface waits for its open requests when it stops.
const uiShutdown = 5 * time.Second

// serveUI serves the read-only web interface until ctx ends.
func serveUI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var cluster clusterFlags
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster.bind(fs)
	addr := fs.String("addr", "127.0.0.1:8090", "address to listen on; the interface has no login of its own")
	logos := fs.Bool("logos", true, "let the page load the logo of each provider from cdn.jsdelivr.net")
	showMap := fs.Bool("map", false, "add a map of the cluster with the dependencies and the incidents; it also reads the workloads, the volumes and the ingresses")
	measure := fs.Bool("probe", false, "with --map, send a GET request to each route, to tell the services that are interrupted from those that still answer")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *measure && !*showMap {
		return errors.New("--probe needs --map")
	}
	reader, err := cluster.client()
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	local := false
	if tcp, ok := listener.Addr().(*net.TCPAddr); ok {
		local = tcp.IP.IsLoopback()
	}
	if !local {
		_, _ = fmt.Fprintln(stderr, "warning: the interface has no login; whoever reaches this address reads every managed resource"+mapWarning(*showMap))
	}
	_, _ = fmt.Fprintf(stdout, "kbridge ui: http://%s\n", listener.Addr())
	server := &http.Server{Handler: ui.Handler(reader, ui.Options{LocalOnly: local, Logos: *logos, Map: *showMap, Probe: *measure}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	return serveUntil(ctx, server, listener)
}

// mapWarning completes the warning about the missing login with what the map shows.
func mapWarning(shown bool) string {
	if shown {
		return ", and the names, addresses and state of the workloads"
	}
	return ""
}

// serveUntil serves until ctx ends, then lets the open requests finish.
func serveUntil(ctx context.Context, server *http.Server, listener net.Listener) error {
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), uiShutdown)
	defer cancel()
	if err := server.Shutdown(grace); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
