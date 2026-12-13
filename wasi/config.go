package wasi

import (
	"io"

	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/wasi/filesystem/preopens"
	"github.com/kjanat/wacogo/wasi/http/types"
)

// HTTPDoer is the minimal interface wasi:http/outgoing-handler uses to
// issue outgoing requests. It is an alias for types.HTTPDoer; *http.Client
// satisfies it.
type HTTPDoer = types.HTTPDoer

// Config configures NewWorld and NewPreview3World.
type Config struct {
	Args       []string
	Env        [][2]string
	InitialCwd string

	Stdout io.Writer
	Stderr io.Writer
	// Stdin is consumed eagerly. Once initialized, the world owns it and
	// closes it if possible, even on a later setup failure. For bounded
	// shutdown supply a reader whose ReadContext honors cancellation.
	// A blocking Read that cannot be interrupted delays Close.
	Stdin io.Reader

	// Preopens, if non-nil, is invoked after the host instances it
	// depends on are constructed. It returns the Preopens
	// implementation to bind to the wasi:filesystem/preopens host
	// component. When nil, an empty preopen set is exposed.
	Preopens func(preopens.Deps) preopens.Preopens

	// HttpClient executes outgoing HTTP requests for
	// wasi:http/outgoing-handler and wasi:http/client. When nil,
	// http.DefaultClient is used.
	//
	// Implementations may modify *http.Request before issuing it (URL,
	// headers, body) or deny it by returning an error. To surface a
	// specific Preview 2 error code, return a *types.CodedError (from
	// wasi/http/types). Preview 3 recognizes HTTP-request-denied and
	// context deadline errors. Other transport failures map to internal-error.
	HttpClient HTTPDoer

	// CallListener, if non-nil, is attached to every host component
	// instance that NewWorld creates. See host.CallListener.
	CallListener host.CallListener
}
