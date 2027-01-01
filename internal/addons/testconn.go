package addons

import (
	"context"
	"fmt"
	"time"
)

// The "Test connection" action of the AI review's card (PLAN M6.8 item 10; DESIGN §10.4). An admin presses it, the
// server makes one minimal provider call with the saved settings and the stored key, and the card shows the
// result. This file holds what the two sides share: the interface the UI calls, and the result, which is a class
// and a few numbers. The words shown are built here from the class alone, so nothing a provider sent, and no key,
// can reach the page through a result.

// The classes of a ConnectionResult.
const (
	// ConnOK: the provider answered a valid reply to the call.
	ConnOK = "ok"
	// ConnOff: the add-on is not active (off, forced off, or held off for a stored key it cannot open), so no
	// call was made: an add-on that is off makes no outbound call (CONTRACT item 94).
	ConnOff = "off"
	// ConnNoKey: no key is stored (or the stored one cannot be opened) and the base URL is not a local server,
	// so no call was made.
	ConnNoKey = "no_key"
	// ConnUnauthorised: the provider answered 401 or 403.
	ConnUnauthorised = "unauthorised"
	// ConnNotFound: the provider answered 400, 404 or 422. The usual cause is an address, path or model name it
	// does not know, but a 400 is also sent for other reasons (an account with too little credit, a parameter a
	// model does not take), so the sentence names the likely causes and does not claim one.
	ConnNotFound = "not_found"
	// ConnMissingHeader: the provider answered 400 and its error names a missing required header (OpenCode Go's
	// MissingSessionID). It is a 400 like ConnNotFound, told apart by a fixed token in the body, which is read
	// and not kept.
	ConnMissingHeader = "missing_header"
	// ConnRateLimited: the provider answered 429 or 503.
	ConnRateLimited = "rate_limited"
	// ConnAddress: the outbound client refused the address (a range that is not allowed, or http to a public host).
	ConnAddress = "address"
	// ConnNetwork: the call did not get an answer: no connection, a timeout, or a redirect (which is not followed).
	ConnNetwork = "network"
	// ConnBadReply: the provider answered, but not with the reply its API documents (or one over the size limit).
	ConnBadReply = "bad_reply"
	// ConnFailed: the provider answered with another status than the ones above.
	ConnFailed = "failed"
	// ConnSetup: the settings could not be read, have no model, or the client could not be set up; no call was made.
	ConnSetup = "setup"
	// ConnBusy: a test is under way, or one ended a moment ago; no call was made.
	ConnBusy = "busy"
)

// ConnectionResult is the outcome of one connection test. Class is one of the Conn constants. Model is the saved
// model name (the admin's own setting) and Latency the time the provider call took, both set for ConnOK. Status
// is the provider's HTTP status for ConnFailed, and RetryAfter the wait a 429 or 503 asked for, 0 for none.
type ConnectionResult struct {
	Class      string
	Model      string
	Latency    time.Duration
	Status     int
	RetryAfter time.Duration
}

// OK reports whether the test passed.
func (r ConnectionResult) OK() bool { return r.Class == ConnOK }

// Text is the sentence the card shows. It is built from the class and the numbers of the result and from
// nothing a provider or an error said. The model name is the admin's own setting, and the page escapes it.
func (r ConnectionResult) Text() string {
	switch r.Class {
	case ConnOK:
		return fmt.Sprintf("OK: the provider answered for model %s in %d ms.", r.Model, r.Latency.Milliseconds())
	case ConnOff:
		return "The add-on is not active (it is off, forced off, or held off because its stored key cannot be opened), so no call was made. Turn it on first."
	case ConnNoKey:
		return "No key stored (or the stored key cannot be opened), and the base URL is not a local server. No call was made."
	case ConnUnauthorised:
		return "Unauthorised: the provider refused the key (HTTP 401 or 403)."
	case ConnNotFound:
		return "Not found or bad model: the provider rejected the address, the model name or the request (HTTP 400, 404 or 422). Check the base URL and the model name first; a 400 can also mean a problem with the provider account, such as too little credit."
	case ConnMissingHeader:
		return "The provider refused the call because a required header is missing. For OpenCode Go, turn on the OpenCode session header setting, with the openai-compatible provider type, and save."
	case ConnRateLimited:
		if r.RetryAfter > 0 {
			return fmt.Sprintf("Rate limited or unavailable: the provider asked for a wait of about %d seconds.", int64((r.RetryAfter+time.Second-1)/time.Second))
		}
		return "Rate limited or unavailable: the provider answered HTTP 429 or 503."
	case ConnAddress:
		return "Address refused: this server may not call that address. Check the base URL and the allowed private ranges."
	case ConnNetwork:
		return "No answer: the connection failed, timed out, or was redirected."
	case ConnBadReply:
		return "Bad reply: the provider answered, but not in the form its API documents."
	case ConnFailed:
		return fmt.Sprintf("The provider answered HTTP %d.", r.Status)
	case ConnSetup:
		return "The settings could not be used (check the model name and the base URL). No call was made."
	case ConnBusy:
		return "A test ran a moment ago or is still running. Wait a few seconds and try again."
	}
	return "The test did not finish."
}

// ConnectionTester runs the connection test of the AI review. The server builds one when the add-on is built in;
// a UI without one offers no button. Implementations never return a key or text from a provider in a result.
type ConnectionTester interface {
	// TestConnection makes at most one provider call with the saved settings and the stored key, and reports
	// its class. It makes no call (ConnBusy) while another test runs or one ended a moment ago.
	TestConnection(ctx context.Context) ConnectionResult
}
