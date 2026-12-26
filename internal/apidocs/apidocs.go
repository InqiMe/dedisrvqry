// Package apidocs serves the documentation page of an API, which Swagger UI renders from the API's OpenAPI document.
// The page loads nothing from anywhere else.
//
// The files in swagger-ui are those of the npm package swagger-ui-dist 5.36.0, unchanged and under the Apache License
// 2.0. The package has the integrity hash
// sha512-Lt6/Kb0gXmLdiabLhvso4VdJP9V7qJWB0zh0gzeXUV3+CMOTzMmvpJRSXN7EAjfwixwmoi9ezDbLHiexC7lA9A==.
// THIRD-PARTY-NOTICES.txt beside them isn't the package's. It gives the licences of the code of others that the script
// and the stylesheet hold.
//
// To take a newer release:
//
//  1. Note the integrity hash that the npm registry gives for that version.
//  2. Download the version's tarball, and check that its SHA-512 hash is the one you noted.
//  3. Replace the files in swagger-ui with those of the same names from the tarball's package directory.
//  4. Write the notices again with notices.sh, whose head says how to run it and what it needs.
//  5. Write the version and the hash into this comment.
//  6. Run the tests, and TestDocsPageInBrowser with -browser.
//
// The stylesheet readable.css is this package's own. It changes what is hard to read in Swagger UI's look.
package apidocs

import (
	"embed"
	"net/http"
)

//go:embed index.html readable.css swagger-ui
var files embed.FS

// Handler answers GET /docs/ with the page, GET /docs/readable.css and GET /docs/swagger-ui/<file> with the files that
// the page loads and GET /openapi.yaml with document. Everything else is not found.
func Handler(document []byte) http.Handler {
	mux := http.NewServeMux()
	// A file server over a whole directory would also list the directory's files, so each route serves one file.
	mux.HandleFunc("GET /docs/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, "index.html")
	})
	mux.HandleFunc("GET /docs/readable.css", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, "readable.css")
	})
	mux.HandleFunc("GET /docs/swagger-ui/{file}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, "swagger-ui/"+r.PathValue("file"))
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		// Go's own table of file types has no entry for YAML.
		w.Header().Set("Content-Type", "application/yaml")
		// A write fails only when the reader has gone, and nobody is left to tell.
		_, _ = w.Write(document)
	})
	return mux
}
