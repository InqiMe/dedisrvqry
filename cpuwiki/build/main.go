// Build adds the processors that Hetzner offers and cpuwiki/cpus.csv lacks to that table, from English Wikipedia. Run it
// in the repository's root:
//
//	go run ./cpuwiki/build
//
// It also writes cpuwiki/commit-message.txt, the message with which the workflow on GitHub commits what changed. It ends
// with status 1 when it failed, and also when cpuwiki/problems.csv has a new problem for a person to look at.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	err := builder.Run(ctx, "cpuwiki", httpclient.LogRequests(http.DefaultTransport, logger), time.Now(), logger)
	cancel()
	if err != nil {
		logger.Error("the job needs a person", "error", err)
		os.Exit(1)
	}
}
