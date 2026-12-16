package main

import (
	_ "embed"

	"spearhook/platform"
)

// Embed the minimal runtime source so the control plane can build the shared
// spearhook-runtime image on demand even when only a single binary is deployed.
//
//go:embed cmd/spearhook-runtime/main.go
var embeddedRuntimeMainSource string

func init() {
	platform.SetRuntimeSource(embeddedRuntimeMainSource)
}
