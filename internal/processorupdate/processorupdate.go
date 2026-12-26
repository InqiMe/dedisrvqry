// Package processorupdate fetches the newest CPU table once a day, so that a running program knows new processors
// without a new installation.
package processorupdate

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

const (
	// Every program that was ever installed goes on asking for this file. So its columns must never change, and a table
	// in another form needs another address.
	address = "https://raw.githubusercontent.com/InqiMe/dedisrvqry/main/cpuwiki/cpus.csv"
	// GitHub limits the downloads of clients that don't log in, and says that it may slow down those that ask too much.
	interval = 24 * time.Hour
	// The computer's network may come up only after the program. Without a second attempt soon after the first, a program
	// that is started every morning and stopped every evening would then never get a new table.
	waitAfterFailedStart = time.Hour
	// The file has about 10 KB. Reading a much larger one takes many times its size in memory, and nothing can recover a
	// program that runs out of it.
	maxFileBytes = 1 << 20
)

// Run fetches the table at once, and then again a day after each attempt, until ctx ends. Only when the first attempt
// fails does the second one follow an hour later. The fetched table takes the place of the one in offers, unless it has
// fewer than half of the CPUs that offers had when Run began. After a failure offers keeps its table, and the log has a
// warning.
func Run(ctx context.Context, client *httpclient.Client, offers *store.Store, logger *slog.Logger) {
	// This is the table that the program came with. Every fetched table is compared with it and not with the one before,
	// because the table could otherwise shrink to nothing in small steps.
	builtIn := len(offers.Table().Entries())
	for attempt := 1; ; attempt++ {
		err := update(ctx, client, offers, builtIn, logger)
		wait := interval
		if err != nil && attempt == 1 {
			wait = waitAfterFailedStart
		}
		// The end of the program also ends a request that is under way, and that is no failure.
		if err != nil && ctx.Err() == nil {
			logger.Warn("the CPU table wasn't updated", "error", err, "next_attempt", time.Now().Add(wait))
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

// update fetches the table once and puts it into offers. builtIn is the number of CPUs that the program came with. A
// panic counts as a failure like any other, because it would otherwise end the program, and again after every start for
// as long as the same file is there.
func update(ctx context.Context, client *httpclient.Client, offers *store.Store, builtIn int,
	logger *slog.Logger) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("the update panicked: %v\n%s", recovered, debug.Stack())
		}
	}()
	body, err := client.Get(ctx, address, "text/plain")
	if err != nil {
		return err
	}
	if len(body) > maxFileBytes {
		return fmt.Errorf("the file has %d bytes, more than the %d that a table may have", len(body), maxFileBytes)
	}
	table, leftOut, err := cpuwiki.Read(bytes.NewReader(body))
	if err != nil {
		return err
	}
	// The collector refuses a list in which the table knows no CPU. So a damaged table with a few rows could leave the
	// program without any server.
	cpus := len(table.Entries())
	if 2*cpus < builtIn {
		return fmt.Errorf("the table has %d usable CPUs, fewer than half of the %d that the program came with", cpus, builtIn)
	}
	offers.SetTable(table)
	logger.Info("updated the CPU table", "cpus", cpus)
	if len(leftOut) > 0 {
		logger.Warn("left out CPUs that this version of the program can't use", "left_out", len(leftOut),
			"reason", leftOut[0])
	}
	return nil
}
