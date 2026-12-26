package tests

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/apidocs"
	"github.com/InqiMe/dedisrvqry/internal/cpudata"
)

var browser = flag.String("browser", "",
	"use the docs page in Chromium and put its pictures into this directory, given as an absolute path; needs node on "+
		"PATH, and PLAYWRIGHT naming a directory whose node_modules holds playwright")

// TestDocsPageInBrowser opens the docs page in a real browser and uses it as a reader does. The script that it runs
// says what it checks.
func TestDocsPageInBrowser(t *testing.T) {
	if *browser == "" {
		t.Skip("run with -browser <directory for the pictures>, which needs node and Playwright")
	}
	document, err := os.ReadFile("../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The project's own CPU table, so that a reader's question for CPUs of some year finds offers, as it would in the
	// running program.
	table, err := cpudata.Load()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", apidocs.Handler(document))
	mux.Handle("/v1/", collectedAPI(t, "testdata", table))
	server := httptest.NewServer(mux)
	defer server.Close()
	output, err := exec.CommandContext(t.Context(), "node", "--max-old-space-size=300", "browser/docs_page.mjs",
		server.URL, *browser).CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Errorf("the docs page: %v", err)
	}
}
