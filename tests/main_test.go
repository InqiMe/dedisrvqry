package tests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"debug/buildinfo"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// proxy is where a program of the test sends its requests.
type proxy struct {
	address     string // A port on this machine, so that no request leaves it.
	outcome     string // What the log says of a request that was sent there.
	certificate string // A file with the certificate that the program is to trust, where the proxy answers over TLS.
}

// Nobody listens on the port of deadProxy, so each fetch fails at once.
var deadProxy = proxy{address: "127.0.0.1:9", outcome: `error="proxyconnect tcp: dial tcp 127.0.0.1:9`}

// TestProgram builds the program and uses it from outside, as a person who starts it does. It shows that the parts are
// wired together and how the program ends. It can't show that a start on a taken port sends no request.
func TestProgram(t *testing.T) {
	// Go's test cache knows only the files that the test itself opens. Without this one, a change to main.go would leave
	// a cached pass standing.
	if _, err := os.ReadFile("../main.go"); err != nil {
		t.Fatal(err)
	}
	document, err := os.ReadFile("../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "dedisrvqry")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "..").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	// Over HTTP/2, Go can send one request again and again with one line in the log, so the program is built not to
	// speak it.
	build, err := buildinfo.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(build.Settings, func(setting debug.BuildSetting) bool {
		return setting.Key == "DefaultGODEBUG" && slices.Contains(strings.Split(setting.Value, ","), "http2client=0")
	}) {
		t.Errorf("the program's build settings are %v, want http2client=0 in DefaultGODEBUG", build.Settings)
	}
	// These two serve the job that adds processors to the table. In the program, they would be code that nobody uses and
	// that everybody who installs it has to download.
	for _, module := range build.Deps {
		if module.Path == "github.com/InqiMe/wikitables" || module.Path == "golang.org/x/net" {
			t.Errorf("the program contains the module %s", module.Path)
		}
	}
	if connection, err := net.DialTimeout("tcp", deadProxy.address, time.Second); err == nil {
		connection.Close()
		t.Fatalf("something listens on %s, so a request could leave this machine through it", deadProxy.address)
	}

	service := startProgram(t, binary, deadProxy, "-listen", "127.0.0.1:0")
	address := service.listeningAddress(t)
	// The requests of the test itself go to this machine directly.
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	get := func(t *testing.T, service *program, path string) (*http.Response, []byte) {
		t.Helper()
		answer, err := client.Get("http://" + service.address + path)
		if err != nil {
			t.Fatalf("GET %s: %v\nthe program wrote:\n%s", path, err, service.written(t))
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return answer, body
	}

	// The service says ok or failing once both lists' first fetches have ended. The third request is the one for the table
	// of processors.
	awaitFetches := func(t *testing.T, service *program) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			_, body := get(t, service, "/v1/health")
			var health struct{ Status string }
			if json.Unmarshal(body, &health) != nil || (health.Status == "ok" || health.Status == "failing") &&
				strings.Count(service.written(t), "msg=request ") >= 3 {
				break
			}
		}
	}
	awaitFetches(t, service)

	cases := []struct {
		name       string
		path       string
		wantStatus int
		wantPath   string                          // The path after redirects.
		check      func(t *testing.T, body []byte) // Nil when the status and the path say enough.
	}{
		{name: "health", path: "/v1/health", wantStatus: http.StatusServiceUnavailable, wantPath: "/v1/health",
			check: func(t *testing.T, body []byte) {
				var health struct {
					Status  string
					Sources []struct {
						ConsecutiveFailures int    `json:"consecutive_failures"`
						LastError           string `json:"last_error"`
					}
				}
				if err := json.Unmarshal(body, &health); err != nil || health.Status != "failing" || len(health.Sources) != 2 {
					t.Fatalf("body = %s, want the status failing and two sources", body)
				}
				for _, source := range health.Sources {
					if source.ConsecutiveFailures != 1 || source.LastError != "the request to the provider failed" {
						t.Errorf("body = %s, want each source with one failed request", body)
					}
				}
			}},
		{name: "offers", path: "/v1/offers", wantStatus: http.StatusOK, wantPath: "/v1/offers",
			check: func(t *testing.T, body []byte) {
				var page struct{ Total *int }
				if err := json.Unmarshal(body, &page); err != nil || page.Total == nil || *page.Total != 0 {
					t.Errorf("body = %s, want a total of 0", body)
				}
			}},
		{name: "CPU table", path: "/v1/cpus", wantStatus: http.StatusOK, wantPath: "/v1/cpus",
			check: func(t *testing.T, body []byte) {
				var table struct{ CPUs []json.RawMessage }
				if err := json.Unmarshal(body, &table); err != nil || len(table.CPUs) == 0 {
					t.Errorf("body = %.200s, want at least one CPU", body)
				}
			}},
		{name: "docs page", path: "/docs", wantStatus: http.StatusOK, wantPath: "/docs/",
			check: func(t *testing.T, body []byte) {
				if !bytes.Contains(body, []byte("swagger-ui-bundle.js")) {
					t.Errorf("body = %.200s, want the page that loads swagger-ui-bundle.js", body)
				}
			}},
		{name: "document", path: "/openapi.yaml", wantStatus: http.StatusOK, wantPath: "/openapi.yaml",
			check: func(t *testing.T, body []byte) {
				if !bytes.Equal(body, document) {
					t.Errorf("body = %.200s, want the bytes of the repository's openapi.yaml", body)
				}
			}},
		{name: "nothing else", path: "/", wantStatus: http.StatusNotFound, wantPath: "/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			answer, body := get(t, service, c.path)
			if answer.StatusCode != c.wantStatus || answer.Request.URL.Path != c.wantPath {
				t.Fatalf("status %d at %s, want %d at %s", answer.StatusCode, answer.Request.URL.Path, c.wantStatus,
					c.wantPath)
			}
			if c.check != nil {
				c.check(t, body)
			}
		})
	}

	t.Run("an argument that is left over", func(t *testing.T) {
		refused := startProgram(t, binary, deadProxy, "foo")
		refused.wait(t, 10*time.Second)
		log := refused.written(t)
		if refused.command.ProcessState.ExitCode() != 2 || strings.Contains(log, "msg=request ") ||
			!strings.Contains(log, `unexpected argument "foo"`) || !strings.Contains(log, "-listen host:port") {
			t.Errorf("the program ended with %v, want status 2, the usage and no request; it wrote:\n%s",
				refused.command.ProcessState, log)
		}
	})

	second := startProgram(t, binary, deadProxy, "-listen", address)
	second.wait(t, 10*time.Second)
	// The exit code is -1 when a signal ended the program.
	if second.command.ProcessState.ExitCode() <= 0 || !strings.Contains(second.written(t), "address already in use") {
		t.Errorf("on a taken port the program ended with %v, want a status other than 0 and the reason; it wrote:\n%s",
			second.command.ProcessState, second.written(t))
	}

	client.CloseIdleConnections()
	service.stop(t)
	// Without these three lines in the log, the check that every request ended at the proxy would hold for no request.
	if log := service.written(t); strings.Count(log, "msg=request ") != 3 {
		t.Errorf("the program wrote:\n%s\nwant one line for the request of each source and one for that of the table", log)
	}

	// What the API serves here is what the program has collected itself, from a stand-in for Hetzner and GitHub.
	t.Run("serves what it collects", func(t *testing.T) {
		service := startProgram(t, binary, standInProxy(t), "-listen", "127.0.0.1:0")
		service.listeningAddress(t)
		awaitFetches(t, service)
		for _, source := range []string{"hetzner-auction", "hetzner-dedicated"} {
			_, body := get(t, service, "/v1/offers?source="+source)
			var page struct{ Total int }
			if err := json.Unmarshal(body, &page); err != nil || page.Total == 0 {
				t.Errorf("%s: body = %.300s, want its offers; the program wrote:\n%s", source, body, service.written(t))
			}
		}
		// The request's line is in the log before the store has the table.
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, body := get(t, service, "/v1/cpus"); bytes.Contains(body, []byte(`"key":"`+newerKey+`"`)) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("/v1/cpus doesn't show %s; the program wrote:\n%s", newerKey, service.written(t))
			}
		}
		service.stop(t)
	})

	// Here the test is the proxy. It takes the program's connections and never answers, so all three fetches wait until
	// the program ends them, and no request leaves this machine. A program that doesn't wait for its fetches still writes
	// their lines in some runs, so there are several.
	t.Run("SIGTERM during its fetches", func(t *testing.T) {
		listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		// Go gives the signal as the cause of a request that ends with it, so the lines also show what ended them.
		silent := proxy{address: listener.Addr().String(), outcome: `error="terminated signal received"`}
		for range 5 {
			service := startProgram(t, binary, silent, "-listen", "127.0.0.1:0")
			if err := listener.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				connection, err := listener.Accept()
				if err != nil {
					t.Fatalf("not all three fetches came to the proxy: %v\nthe program wrote:\n%s", err, service.written(t))
				}
				defer connection.Close()
			}
			service.stop(t)
			if log := service.written(t); strings.Count(log, "msg=request ") != 3 {
				t.Errorf("the program wrote:\n%s\nwant the lines of the three fetches that it ended", log)
			}
		}
	})
}

// newerKey is a processor that the built-in table lacks, because no made-up one may stand in it.
const newerKey = "ryzen-9999x"

// standInProxy starts a stand-in for www.hetzner.com, which answers with the fixtures, and for GitHub, which answers
// with the repository's own table and a row for newerKey. Its proxy takes every request to it. The stand-in's
// certificate signs itself.
func standInProxy(t *testing.T) proxy {
	t.Helper()
	// GenerateKey fails only when the source of randomness does.
	public, key, _ := ed25519.GenerateKey(nil)
	template := &x509.Certificate{SerialNumber: big.NewInt(1),
		DNSNames:  []string{"www.hetzner.com", "raw.githubusercontent.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	table, tableErr := os.ReadFile("../cpuwiki/cpus.csv")
	if tableErr != nil {
		t.Fatal(tableErr)
	}
	table = append(table, newerKey+",amd,Ryzen 9,Ryzen 9 9999X,2026,16,32,test page,1\n"...)
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
	file := filepath.Join(t.TempDir(), "certificate.pem")
	if err == nil {
		err = os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	standIn := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "raw.githubusercontent.com" {
			// A write fails only when the program has gone, and the test then ends with that.
			_, _ = w.Write(table)
			return
		}
		// The files of the two sources have names of their own.
		files, _ := filepath.Glob(filepath.Join("testdata", "hetzner-*", path.Base(r.URL.Path)))
		http.ServeFile(w, r, strings.Join(files, ""))
	}))
	standIn.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{certificate}, PrivateKey: key}}}
	standIn.StartTLS()
	t.Cleanup(standIn.Close)
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		far, dialErr := net.Dial("tcp", standIn.Listener.Addr().String())
		near, _, err := http.NewResponseController(w).Hijack()
		if err := errors.Join(dialErr, err); err != nil {
			t.Error(err)
			return
		}
		defer far.Close()
		defer near.Close()
		_, _ = io.WriteString(near, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(far, near) }()
		_, _ = io.Copy(near, far)
	}))
	t.Cleanup(tunnel.Close)
	return proxy{address: tunnel.Listener.Addr().String(), outcome: "status=200", certificate: file}
}

// program is a started dedisrvqry.
type program struct {
	command *exec.Cmd
	address string        // Where it listens, once listeningAddress has read it.
	log     string        // The file that holds what the program writes.
	ended   chan struct{} // It is closed when the program has ended, and command.ProcessState is set by then.
}

// startProgram starts the program with the arguments, behind the proxy. When the test ends, it ends the program if that
// still runs, and holds every request that the program logged to what the proxy does with it.
func startProgram(t *testing.T, binary string, via proxy, arguments ...string) *program {
	t.Helper()
	output, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	p := &program{command: exec.Command(binary, arguments...), log: output.Name(), ended: make(chan struct{})}
	// Go's default transport sends every request to the proxy of these variables, and reads SSL_CERT_FILE, when it names a
	// file, beside the system's certificates. The program gets no other variable, so none of this machine's can name
	// another proxy or a host that is asked directly.
	address := "http://" + via.address
	p.command.Env = []string{"HTTPS_PROXY=" + address, "HTTP_PROXY=" + address, "NO_PROXY=", "no_proxy=",
		"SSL_CERT_FILE=" + via.certificate}
	p.command.Stdout, p.command.Stderr = output, output
	if err := p.command.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		// How the program ended is read from command.ProcessState.
		_ = p.command.Wait()
		close(p.ended)
	}()
	t.Cleanup(func() {
		// Kill fails only for a program that has ended already.
		_ = p.command.Process.Kill()
		<-p.ended
		// A line about an answered request has a status= and no error, so it fails here too.
		for line := range strings.Lines(p.written(t)) {
			if strings.Contains(line, "msg=request ") && !strings.Contains(line, via.outcome) {
				t.Errorf("a request's line doesn't say %s: %s", via.outcome, line)
			}
		}
	})
	return p
}

// written returns what the program has written so far.
func (p *program) written(t *testing.T) string {
	t.Helper()
	log, err := os.ReadFile(p.log)
	if err != nil {
		t.Fatal(err)
	}
	return string(log)
}

// listeningAddress waits for the line in which the program names its address.
func (p *program) listeningAddress(t *testing.T) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for line := range strings.Lines(p.written(t)) {
			if _, address, found := strings.Cut(line, "msg=listening address="); found && strings.HasSuffix(address, "\n") {
				p.address = strings.TrimSpace(address)
				return p.address
			}
		}
		select {
		case <-p.ended:
			t.Fatalf("the program ended before it logged an address; it wrote:\n%s", p.written(t))
		default:
		}
	}
	t.Fatalf("the program logged no address; it wrote:\n%s", p.written(t))
	return ""
}

// stop sends SIGTERM, and demands that the program then ends with status 0 within five seconds.
func (p *program) stop(t *testing.T) {
	t.Helper()
	if err := p.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM: %v\nthe program wrote:\n%s", err, p.written(t))
	}
	p.wait(t, 5*time.Second)
	if p.command.ProcessState.ExitCode() != 0 {
		t.Errorf("after SIGTERM the program ended with %v, want status 0", p.command.ProcessState)
	}
}

// wait waits until the program has ended.
func (p *program) wait(t *testing.T, limit time.Duration) {
	t.Helper()
	select {
	case <-p.ended:
	case <-time.After(limit):
		t.Fatalf("the program still runs after %v; it wrote:\n%s", limit, p.written(t))
	}
}
