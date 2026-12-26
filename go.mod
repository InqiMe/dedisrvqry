module github.com/InqiMe/dedisrvqry

go 1.27.0

// The program and the recording, which is a test, ask the providers over HTTP/1.1 only. Over HTTP/2, a server that
// refuses each new connection would be asked again and again for two minutes, and the log would show one line for all
// of it.
godebug http2client=0

tool honnef.co/go/tools/cmd/staticcheck

require (
	github.com/InqiMe/wikitables v0.1.0
	github.com/cenkalti/backoff/v7 v7.1.0
	github.com/getkin/kin-openapi v0.154.0
	github.com/yuin/goldmark/v2 v2.2.1
)

require (
	github.com/BurntSushi/toml v1.4.1-0.20240526193622-a339e1f7089c // indirect
	github.com/go-openapi/jsonpointer v0.22.5 // indirect
	github.com/go-openapi/swag/jsonname v0.25.5 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/exp/typeparams v0.0.0-20231108232855-2478ac86f678 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
	honnef.co/go/tools v0.8.2 // indirect
)
