module github.com/kayiik/facet

go 1.26.6

require (
	github.com/gorilla/websocket v1.5.3
	github.com/kolonist/edgetts v1.0.1
	github.com/modelcontextprotocol/go-sdk v1.6.1
	golang.org/x/sys v0.46.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.36.0 // indirect
	golang.org/x/tools v0.47.0 // indirect
)

// Local patch for proxy-aware Edge TTS WebSocket connections.
replace github.com/kolonist/edgetts => ./third_party/edgetts
