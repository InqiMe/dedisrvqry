package tests

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/httpapi"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/processorupdate"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// answersWith returns a transport that gives every request this answer.
func answersWith(status int, body string) roundTripperFunc {
	return func(req *http.Request) (*http.Response, error) { return response(req, status, nil, []byte(body)), nil }
}

// startProcessorUpdate runs the daily download in a synctest bubble, and returns a function that ends it. That has to
// work without any wait.
func startProcessorUpdate(t *testing.T, transport http.RoundTripper, offers *store.Store, logged *bytes.Buffer) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		processorupdate.Run(ctx, httpclient.New(transport), offers, slog.New(slog.NewJSONHandler(logged, nil)))
	}()
	return func() {
		t.Helper()
		select {
		case <-stopped:
			t.Error("Run returned before its context ended")
		default:
		}
		cancelled := time.Now()
		cancel()
		<-stopped
		if waited := time.Since(cancelled); waited != 0 {
			t.Errorf("Run returned %v after its context ended", waited)
		}
	}
}

// warningsIn returns the log's warnings and errors. The page for those who run the program has to explain each of them
// under its own words, because that is what they look for.
func warningsIn(t *testing.T, logged *bytes.Buffer) []logRecord {
	t.Helper()
	records := slices.DeleteFunc(logRecords(t, logged), func(record logRecord) bool { return record.Level == "INFO" })
	document := documentText(t, "docs/running-it-for-others.md")
	for _, record := range records {
		if !strings.Contains(document, "`"+record.Msg+"`") {
			t.Errorf("the document doesn't explain the warning %q", record.Msg)
		}
	}
	return records
}

// TestProcessorUpdate runs three days. The first and the third bring a table, and the second fails in every way that a
// case names. After that day, everything has to be as it was, apart from one warning.
func TestProcessorUpdate(t *testing.T) {
	const (
		others = "epyc-7402,amd,EPYC,EPYC 7402,2019,24,48,test page,1\n" +
			"ryzen-3700x,amd,Ryzen 7,Ryzen 7 3700X,2019,8,16,test page,1\n"
		row = "core-i7-6700,intel,Core i7,Core i7-6700,"
	)
	cases := []struct {
		name    string
		second  roundTripperFunc
		reasons []string // What the warning's error has to hold.
	}{
		{"a 404", answersWith(http.StatusNotFound, cputableHeader+row+"2016,4,8,test page,1\n"),
			[]string{"404 Not Found"}},
		{"a wrong header", answersWith(http.StatusOK, "key,model\ncore-i7-6700,Core i7-6700\n"), []string{"header"}},
		// The collector refuses a list in which the table knows no processor, so with this table no server would be left.
		{"another processor alone", answersWith(http.StatusOK, cputableHeader+
			"xeon-w-2145,intel,Xeon W,Xeon W-2145,2017,8,16,test page,1\n"), []string{"1 usable", "the 5 that"}},
		{"no answer", func(*http.Request) (*http.Response, error) { return nil, errors.New("no route to the host") },
			[]string{"no route to the host"}},
		// The log needs the stack as well, since a panic's text alone seldom tells where it came from.
		{"a panic", func(*http.Request) (*http.Response, error) { panic("the stand-in broke") },
			[]string{"the stand-in broke", "processorupdate.go"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				offers := store.New(matchTable(t))
				offers.Replace(store.Snapshot{Source: "alpha",
					Offers: []store.MatchedOffer{{Offer: offer.Offer{ID: "a", CPU: offer.CPU{Name: "Intel Core i7-6700"}}}}})
				fetched := []collect.Status{{Source: "alpha", Provider: "p", LastSuccess: bubbleStart}}
				api := httpapi.New(offers, func() []collect.Status { return fetched }, slog.New(slog.DiscardHandler))
				health := func() string { return ask(api, "/v1/health").Body.String() }
				healthBefore := health()

				var asked []time.Duration
				days := []roundTripperFunc{answersWith(http.StatusOK, cputableHeader+row+"2015,4,8,test page,1\n"+others),
					c.second, answersWith(http.StatusOK, cputableHeader+row+"2017,4,8,test page,1\n"+others)}
				var logged bytes.Buffer
				stop := startProcessorUpdate(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					asked = append(asked, time.Since(bubbleStart))
					return days[min(len(asked), len(days))-1](req)
				}), offers, &logged)

				// after looks a minute after an attempt. The year is that of the held offer.
				after := func(day string, year int) {
					t.Helper()
					synctest.Wait()
					if got, _ := offers.Query(store.Query{Limit: 1}).Listings[0].CPUYear(); got != year {
						t.Errorf("after the %s day, the held offer has the year %d, want %d", day, got, year)
					}
					if got := offers.Table().Entries()[0].Year; got != year {
						t.Errorf("after the %s day, the table has the year %d, want %d", day, got, year)
					}
					if got := health(); got != healthBefore {
						t.Errorf("after the %s day, health says %s, want still %s", day, got, healthBefore)
					}
				}
				time.Sleep(time.Minute)
				after("first", 2015)
				time.Sleep(24 * time.Hour)
				after("second", 2015)
				time.Sleep(24 * time.Hour)
				after("third", 2017)
				stop()

				if want := []time.Duration{0, 24 * time.Hour, 48 * time.Hour}; !slices.Equal(asked, want) {
					t.Errorf("the requests went out after %v, want %v", asked, want)
				}
				got := warningsIn(t, &logged)
				if len(got) != 1 {
					t.Fatalf("the log has the warnings %+v, want one", got)
				}
				if at, next := got[0].Time.Sub(bubbleStart), got[0].NextAttempt.Sub(bubbleStart); at != 24*time.Hour ||
					next != 48*time.Hour {
					t.Errorf("the warning comes after %v and names %v, want the second day and the third", at, next)
				}
				for _, reason := range c.reasons {
					if !strings.Contains(got[0].Error, reason) {
						t.Errorf("the warning gives the error %q, want one with %q", got[0].Error, reason)
					}
				}
			})
		})
	}
}

// TestProcessorUpdateLimits tries both sides of the limits for a table. The program comes with four processors.
func TestProcessorUpdateLimits(t *testing.T) {
	rows := []string{
		"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n",
		"epyc-7402,amd,EPYC,EPYC 7402,2019,24,48,test page,1\n",
		"ryzen-3700x,amd,Ryzen 7,Ryzen 7 3700X,2019,8,16,test page,1\n",
		"ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1\n",
	}
	table := func(count int) string { return cputableHeader + strings.Join(rows[:count], "") }
	// sized returns the table with a comment that brings the file to the size.
	sized := func(count, size int) string {
		text := table(count) + "#"
		return text + strings.Repeat("x", size-len(text)-1) + "\n"
	}
	cases := []struct {
		name  string
		files []string // What each day brings.
		held  []int    // How many processors the program knows after each day.
	}{
		// The table is compared with the one that the program came with. Compared with the one from the day before, it could
		// shrink to nothing in small steps.
		{"half of the processors, and then half of those", []string{table(2), table(1)}, []int{2, 2}},
		{"1 MiB, and then a byte more", []string{sized(3, 1<<20), sized(4, 1<<20+1)}, []int{3, 3}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				offers := store.New(readCPUTable(t, table(4)))
				var logged bytes.Buffer
				asked := 0
				stop := startProcessorUpdate(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					asked++
					return response(req, http.StatusOK, nil, []byte(c.files[asked-1])), nil
				}), offers, &logged)
				var held []int
				time.Sleep(time.Minute)
				for range c.files {
					synctest.Wait()
					held = append(held, len(offers.Table().Entries()))
					if len(held) < len(c.files) {
						time.Sleep(24 * time.Hour)
					}
				}
				stop()
				if !slices.Equal(held, c.held) {
					t.Errorf("the program knows %v processors after each day, want %v", held, c.held)
				}
				if got := warningsIn(t, &logged); len(got) != 1 {
					t.Errorf("the log has the warnings %+v, want one", got)
				}
			})
		})
	}
}

// TestProcessorUpdateAfterStart guards a computer that starts the program before its network is up and is switched off
// every day. It would never get a new table if the program waited a day after its first attempt too.
func TestProcessorUpdateAfterStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offers := store.New(matchTable(t))
		var logged bytes.Buffer
		var asked, named []time.Duration
		stop := startProcessorUpdate(t, roundTripperFunc(func(*http.Request) (*http.Response, error) {
			asked = append(asked, time.Since(bubbleStart))
			return nil, errors.New("no route to the host")
		}), offers, &logged)
		time.Sleep(49*time.Hour + time.Minute)
		stop()
		if want := []time.Duration{0, time.Hour, 25 * time.Hour, 49 * time.Hour}; !slices.Equal(asked, want) {
			t.Errorf("the requests went out after %v, want %v", asked, want)
		}
		for _, warning := range warningsIn(t, &logged) {
			named = append(named, warning.NextAttempt.Sub(bubbleStart))
		}
		if want := []time.Duration{time.Hour, 25 * time.Hour, 49 * time.Hour, 73 * time.Hour}; !slices.Equal(named, want) {
			t.Errorf("the warnings name the next attempts %v, want %v", named, want)
		}
	})
}

// TestProcessorUpdateLeavesOutRows guards that a program takes what it can use of a table that is newer than itself,
// and says how much it lacks and why.
func TestProcessorUpdateLeavesOutRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offers := store.New(readCPUTable(t, cputableHeader+"core-i7-6700,intel,Core i7,Core i7-6700,2014,4,8,test page,1\n"))
		var logged bytes.Buffer
		stop := startProcessorUpdate(t, answersWith(http.StatusOK, cputableHeader+
			"ryzen-5950x,arm,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1\n"+
			"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n"+
			"epyc-7402,amd,EPYC,EPYC 7402,soon,24,48,test page,1\n"), offers, &logged)
		synctest.Wait()
		stop()
		if entries := offers.Table().Entries(); len(entries) != 1 || entries[0].Year != 2015 {
			t.Errorf("the table is %+v, want the one usable row", entries)
		}
		got := warningsIn(t, &logged)
		if len(got) != 1 || got[0].LeftOut != 2 || !strings.Contains(got[0].Reason, `row "ryzen-5950x": vendor "arm"`) {
			t.Errorf("the log has the warnings %+v, want one for two rows with the reason of the first", got)
		}
	})
}

// TestProcessorUpdateStops guards that the end of the program doesn't wait for GitHub's answer, and that the log
// doesn't call it a failure.
func TestProcessorUpdateStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offers := store.New(matchTable(t))
		var logged bytes.Buffer
		asked := false
		stop := startProcessorUpdate(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			asked = true
			<-req.Context().Done()
			return nil, req.Context().Err()
		}), offers, &logged)
		synctest.Wait()
		stop()
		if got := warningsIn(t, &logged); !asked || len(got) != 0 {
			t.Errorf("asked is %v and the log has the warnings %+v, want a request and no warning", asked, got)
		}
	})
}
