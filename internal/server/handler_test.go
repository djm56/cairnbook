package server

import (
	"log/slog"
	"net/http"

	"github.com/djm56/cairnbook/internal/store"
)

// Handler returns a KEY-ONLY handler over st, for tests: it is not the served handler. The UI it
// builds has no accounts, so POST /ui/signin is the one key form of DESIGN §5.5 with NO sign-in
// CSRF value, NO per-address throttle, NO audit event and NO password sign-in, and a password
// session in the forced-change state is sent to a password page that is not routed (404). It
// takes the zero Transport, so the UI's cookie is not Secure and HSTS is not sent. A served server
// runs productionHandler, which Run uses; nothing outside the tests may use this one. It is in a
// _test.go file so that no non-test code can.
func Handler(st *store.Store, logger *slog.Logger) http.Handler {
	return NewHandler(st, logger, Transport{})
}

// NewHandler is Handler with the transport the server is reached over. It is key-only in the
// same way, with none of the sign-in protections of productionHandler (see Handler); the tests use
// it to reach the UI's headers and cookie flags over each Transport.
func NewHandler(st *store.Store, logger *slog.Logger, tr Transport) http.Handler {
	h, _ := buildHandler(st, logger, tr, false, nil, AddonSetup{})
	return h
}
