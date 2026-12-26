package tests

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/apidocs"
)

// TestDocsPageFiles asks for the files of the docs page as a browser does.
func TestDocsPageFiles(t *testing.T) {
	const document = "openapi: 3.1.0\n"
	handler := apidocs.Handler([]byte(document))
	get := func(t *testing.T, path string) (int, string, string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		body, err := io.ReadAll(recorder.Result().Body)
		if err != nil {
			t.Fatal(err)
		}
		return recorder.Code, recorder.Header().Get("Content-Type"), string(body)
	}

	t.Run("status", func(t *testing.T) {
		for _, c := range []struct {
			path string
			want int
		}{
			// The Apache License asks for these two beside the bundle, and the third names what is inside it.
			{"/docs/swagger-ui/LICENSE", http.StatusOK},
			{"/docs/swagger-ui/NOTICE", http.StatusOK},
			{"/docs/swagger-ui/swagger-ui-bundle.js.LICENSE.txt", http.StatusOK},
			{"/docs/swagger-ui/swagger-ui-standalone-preset.js", http.StatusNotFound},
			{"/docs/swagger-ui/", http.StatusNotFound},
			{"/", http.StatusNotFound},
		} {
			if status, _, _ := get(t, c.path); status != c.want {
				t.Errorf("GET %s: status %d, want %d", c.path, status, c.want)
			}
		}
	})

	t.Run("document", func(t *testing.T) {
		status, contentType, body := get(t, "/openapi.yaml")
		if status != http.StatusOK || contentType != "application/yaml" || body != document {
			t.Errorf("status %d, type %q, body %q, want 200, application/yaml and the bytes of the document",
				status, contentType, body)
		}
	})

	// The page has to work without a connection to anywhere else, so everything it names lies beside it.
	t.Run("page", func(t *testing.T) {
		status, contentType, body := get(t, "/docs/")
		if status != http.StatusOK || !strings.HasPrefix(contentType, "text/html") {
			t.Fatalf("status %d, type %q, want 200 and text/html", status, contentType)
		}
		base := &url.URL{Path: "/docs/"}
		named := 0
		for _, match := range regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(body, -1) {
			address := match[1]
			if strings.HasPrefix(address, "data:") {
				continue
			}
			named++
			reference, err := url.Parse(address)
			if err != nil || reference.Scheme != "" || reference.Host != "" || strings.HasPrefix(address, "/") {
				t.Errorf("%q isn't a relative path", address)
				continue
			}
			path := base.ResolveReference(reference).Path
			if status, _, file := get(t, path); status != http.StatusOK || file == "" {
				t.Errorf("GET %s: status %d with %d bytes, want 200 and the file", path, status, len(file))
			}
		}
		// A page that names no file would pass without having been looked at.
		if named < 2 {
			t.Errorf("the page names %d files, want at least 2", named)
		}
	})
}

// TestSwaggerUINotices holds the file of third-party notices to Swagger UI's script, so that an update of the script can't
// leave the file behind unnoticed, or take it out. It asks only for a few libraries whose presence the script's own text
// shows, and for those that the stylesheet names. The whole list comes from a build of Swagger UI, which notices.sh makes.
func TestSwaggerUINotices(t *testing.T) {
	handler := apidocs.Handler(nil)
	get := func(path string) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, want 200", path, recorder.Code)
		}
		return recorder.Body.String()
	}
	script := get("/docs/swagger-ui/swagger-ui-bundle.js")
	notices := get("/docs/swagger-ui/THIRD-PARTY-NOTICES.txt")
	version := regexp.MustCompile(`PACKAGE_VERSION:"([^"]+)"`).FindStringSubmatch(script)
	if version == nil {
		t.Fatal("the script no longer names its version")
	}
	if !strings.Contains(notices, "those of Swagger UI "+version[1]+",") {
		t.Errorf("the notices aren't those of the script's version, %s", version[1])
	}
	banners := regexp.MustCompile(`/\*! (\S+) v(\d+\.\d+\.\d+)`).FindAllStringSubmatch(get("/docs/swagger-ui/swagger-ui.css"), -1)
	if len(banners) < 2 {
		t.Errorf("the stylesheet names %d libraries, want at least 2", len(banners))
	}
	for _, banner := range banners {
		if !strings.Contains(notices, "\n"+banner[1]+" "+banner[2]+",") {
			t.Errorf("the notices have no entry for %s %s", banner[1], banner[2])
		}
	}
	for _, c := range []struct{ library, shownBy string }{
		{"autolinker", "Autolinker"},
		{"core-js-pure", "Denis Pushkarev"},
		{"highlight.js", "https://github.com/highlightjs/highlight.js/"},
		{"js-yaml", "removed in js-yaml 4"},
		{"lodash", "__lodash_placeholder__"},
		{"redux", "@@redux/INIT"},
		{"remarkable", "Remarkable"},
		{"zenscroll", "zenscrollY"},
	} {
		if !strings.Contains(script, c.shownBy) {
			t.Errorf("the script no longer shows %s by %q", c.library, c.shownBy)
		}
		// A library's entry begins a line with its name and version.
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(c.library) + ` \d+\.\d+\.\d+,`).MatchString(notices) {
			t.Errorf("the notices have no entry for %s", c.library)
		}
	}
}
