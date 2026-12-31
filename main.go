// Dedisrvqry finds dedicated servers at Hetzner, in the server auction and the regular line-up. It reads both lists on
// a schedule, and fetches the newest CPU table from GitHub once a day. It answers queries about the offers through a
// REST API under /v1/, and serves the API's documentation page at /docs/, where you can search in the browser. Start it
// with "dedisrvqry", which listens on 127.0.0.1:8080, or name another address with "-listen <host>:<port>".
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/apidocs"
	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/httpapi"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/processorupdate"
	"github.com/InqiMe/dedisrvqry/internal/source"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// The API's document is embedded so that the program needs no file next to it.
//
//go:embed openapi.yaml
var document []byte

func main() {
	address := flag.String("listen", "127.0.0.1:8080",
		"the `host:port` to listen on; without a host, every network can reach the service")
	flag.Parse()
	// The flag package stops at the first word that isn't a flag. Going on without it would start the service, and ask
	// the providers, for somebody who typed "dedisrvqry help".
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected argument %q\n", flag.Arg(0))
		flag.Usage()
		os.Exit(2)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, *address, logger)
	stop()
	if err != nil {
		logger.Error("the service failed", "error", err)
		os.Exit(1)
	}
}

// run serves the API and the documentation page on address, collects the providers' offers and keeps the CPU table up to
// date, until ctx ends or the server fails. It returns when no fetch is left running.
func run(ctx context.Context, address string, logger *slog.Logger) error {
	table, err := cpuwiki.BuiltIn()
	if err != nil {
		return fmt.Errorf("load the CPU table: %w", err)
	}
	offers := store.New(table)
	// The requests have to go through http.DefaultTransport, which follows HTTPS_PROXY. The program's test relies on
	// that to keep them on the machine that it runs on.
	client := httpclient.New(httpclient.LogRequests(http.DefaultTransport, logger))
	collector := collect.New(source.All(client, logger), offers, logger)
	mux := http.NewServeMux()
	mux.Handle("/v1/", httpapi.New(offers, collector.Statuses, logger))
	mux.Handle("/", apidocs.Handler(document))

	// The port is taken before the first fetch, so that a second start on it ends without asking anybody.
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	logger.Info("listening", "address", listener.Addr().String())

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		// Without these two limits, a client that doesn't send its body, or doesn't take its answer, holds its connection
		// without an end. Two minutes are enough for the largest answer, Swagger UI's script, on a slow line.
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 2 * time.Minute,
		// Without it, Go keeps an idle connection open for ever.
		IdleTimeout: 2 * time.Minute,
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	// The fetches end with ctx, so that no request goes out while the server shuts down. stopFetching ends them when the
	// server has failed.
	fetching, stopFetching := context.WithCancel(ctx)
	var fetches sync.WaitGroup
	fetches.Go(func() { collector.Run(fetching) })
	fetches.Go(func() { processorupdate.Run(fetching, client, offers, logger) })

	// Serve returns before Shutdown only when the server has failed.
	select {
	case err = <-served:
	case <-ctx.Done():
	}
	limit, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdown := server.Shutdown(limit)
	if errors.Is(shutdown, context.DeadlineExceeded) {
		shutdown = fmt.Errorf("answers were still being sent after ten seconds: %w", shutdown)
	}
	err = errors.Join(err, shutdown)
	stopFetching()
	fetches.Wait()
	return err
}
