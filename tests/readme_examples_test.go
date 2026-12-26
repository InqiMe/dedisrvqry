package tests

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/cpudata"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/source"
)

// An API example of the README is a request with curl, at most one paragraph, and the JSON that the request answers.
var readmeExample = regexp.MustCompile(
	"```sh\ncurl -s 'http://127\\.0\\.0\\.1:8080(/[^']*)'\n```\n\n(?:(?:[^\n]+\n)+\n)?```json\n((?:[^\n]*\n)*?)```\n")

var timeStamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)

// documentText returns a document of this repository. Reading it here also tells Go's test cache that a change to it
// needs a new run.
func documentText(t *testing.T, path string) string {
	t.Helper()
	document, err := os.ReadFile("../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(document)
}

// TestReadmeExamples sends each request of the README's API examples to the API as the program has it, with the
// program's own sources and CPU table, over the made-up feeds in testdata. The README must show the
// answer, apart from its times.
func TestReadmeExamples(t *testing.T) {
	readme := documentText(t, "README.md")
	examples := readmeExample.FindAllStringSubmatch(readme, -1)
	// Without this, an example that is written in another way would drop out of the test.
	if blocks := strings.Count(readme, "```json"); len(examples) == 0 || len(examples) != blocks {
		t.Fatalf("the README has %d JSON blocks, and %d of them follow a request with curl", blocks, len(examples))
	}
	table, err := cpudata.Load()
	if err != nil {
		t.Fatal(err)
	}
	api, _ := fetchOnce(t, fixtureSources("testdata"), table)
	for _, example := range examples {
		address, shown := example[1], example[2]
		t.Run(address, func(t *testing.T) {
			answer := ask(api, address)
			if answer.Code != http.StatusOK {
				t.Fatalf("status %d; body %s", answer.Code, answer.Body)
			}
			checkJSON(t, timeStamp.ReplaceAll(answer.Body.Bytes(), []byte("TIME")),
				timeStamp.ReplaceAllString(shown, "TIME"))
		})
	}
}

// TestDocumentedRequests holds the table of what the program asks Hetzner for, and its User-Agent, to the sources.
// Every request is answered with 404, so that a source with a fallback asks for that too.
func TestDocumentedRequests(t *testing.T) {
	document := documentText(t, "docs/requests-to-hetzner.md")
	every := func(interval time.Duration) string {
		if interval%time.Hour == 0 {
			return fmt.Sprintf("every %d hours", interval/time.Hour)
		}
		return fmt.Sprintf("every %d minutes", interval/time.Minute)
	}
	var interval time.Duration
	asked := 0
	client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		asked++
		row := regexp.MustCompile(`(?m)^\| .*` + regexp.QuoteMeta("`"+req.URL.String()+"`") + `.*$`).FindString(document)
		if !strings.Contains(row, every(interval)) {
			t.Errorf("the document's row for %s is %q, want one that says %q", req.URL, row, every(interval))
		}
		if agent := req.Header.Get("User-Agent"); !strings.Contains(document, "`"+agent+"`") {
			t.Errorf("the document doesn't name the User-Agent %q", agent)
		}
		return response(req, http.StatusNotFound, nil, nil), nil
	}))
	for _, s := range source.All(client, slog.New(slog.DiscardHandler)) {
		interval = s.Interval()
		_, _ = s.Fetch(t.Context())
	}
	// A row too many would name a request that the program doesn't make.
	if rows := len(regexp.MustCompile("(?m)^\\| `https://.*$").FindAllString(document, -1)); rows != asked {
		t.Errorf("the document's table has %d addresses, and the sources ask %d", rows, asked)
	}
}
