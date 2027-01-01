package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/outbound"
)

// The provider clients of the AI review (PLAN M6.8 item 6, cut d, part 1; DESIGN §10.4). Two clients sit behind
// one interface, Completer: the Anthropic Messages API and an OpenAI-compatible Chat Completions endpoint
// (a gateway, or a local server such as Ollama). Each takes a system text and a user text and returns the
// reply text with the token counts the provider reported.
//
// Every request goes through an outbound.Doer, so the outbound client's rules apply: https except to this
// machine or an allowed private range, no redirect, the address checked after resolution, a size limit and a
// time limit. There is no other HTTP path here. The caller builds that client; it should set
// outbound.Options.MaxResponseBytes to MaxProviderBody and AllowPrivate from the add-on's allowed-ranges
// setting.
//
// The key is held in a type that prints as hidden, is put in the provider's auth header and nowhere else, and
// no error from this file holds it, the request body or the response body. An error names the provider and
// the HTTP status at most.
//
// Nothing here calls core, writes a suggestion or checks whether the add-on is active: the run that uses a
// Completer checks AddonActive before each Complete (PLAN M6.8 item 2, cut b).

// MaxProviderBody is the largest response body a client accepts, in bytes. It is a little above the 1 MiB
// that core accepts as the model's text (core.ValidateReviewOutput), to leave room for the provider's
// envelope. Build the outbound client with it as MaxResponseBytes; a client given a bigger body by another
// Doer still refuses it (ErrReplyTooLarge).
const MaxProviderBody int64 = 2 << 20

// anthropicVersion is the value of the anthropic-version header the Messages API requires.
const anthropicVersion = "2023-06-01"

// maxRetryAfter is the longest Retry-After a client reports: the scheduler's own ceiling is the same
// (server.DefaultMaxRetryAfter), and a cap here keeps a hostile value from overflowing a Duration.
const maxRetryAfter = 24 * time.Hour

// maxErrorBodyCheck is how much of a 400 answer's body is searched for a missingHeaderTokens entry. The body
// is already capped at MaxProviderBody by the outbound client; this keeps the search small.
const maxErrorBodyCheck = 4096

// missingHeaderTokens are the fixed strings that mark a 400 as "a required header is missing". OpenCode Go's
// error type is MissingSessionID and its message names x-opencode-session. The body is only searched for
// these; nothing of it is copied anywhere.
var missingHeaderTokens = [][]byte{[]byte("MissingSessionID"), []byte("x-opencode-session")}

// userAgentBase is the product name of the User-Agent every provider request carries.
const userAgentBase = "cairnbook"

// clientVersion is the build version put in the User-Agent. It is set once at server start
// (SetClientVersion) and read per request, so it is atomic.
var clientVersion atomic.Value

// SetClientVersion sets the build version that the User-Agent of provider requests carries ("cairnbook/<v>").
// A value with a character outside letters, digits and . _ + - , or an empty one, is stored as "dev", so a
// version string can never put a header line break or other text into a request.
func SetClientVersion(v string) {
	if v == "" || len(v) > 64 {
		v = "dev"
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '+' || c == '-') {
			v = "dev"
			break
		}
	}
	clientVersion.Store(v)
}

// UserAgent returns the User-Agent value of provider requests: "cairnbook/<version>", or "cairnbook/dev" when
// no version was set.
func UserAgent() string {
	v, _ := clientVersion.Load().(string)
	if v == "" {
		v = "dev"
	}
	return userAgentBase + "/" + v
}

// NewSessionID returns a value for the x-opencode-session header: "cairnbook-" and 16 random hex characters,
// made once for a run or a connection test and used for every call in it. It is random, so it holds no host
// name, user, project or key material, and it identifies nothing. It returns an error only if the system's
// random source fails.
func NewSessionID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("review: a session id could not be made")
	}
	return "cairnbook-" + hex.EncodeToString(b[:]), nil
}

// Option changes how NewCompleter builds a client.
type Option func(*base)

// WithSession makes an OpenAI-compatible client send "x-opencode-session: id" on every request, as OpenCode Go
// requires. The Anthropic client ignores it. An id that is empty or holds a character outside printable ASCII
// is ignored, so no header is sent with it.
func WithSession(id string) Option {
	return func(b *base) {
		for i := 0; i < len(id); i++ {
			if id[i] <= 0x20 || id[i] >= 0x7f {
				return
			}
		}
		b.session = id
	}
}

// Errors a Completer returns, matched with errors.Is. None holds a key, a request body or a response body.
var (
	// ErrBadReply is a reply that is not the JSON the provider's API documents, or holds no text.
	ErrBadReply = errors.New("review: the provider's reply could not be read")
	// ErrReplyTooLarge is a response body over MaxProviderBody.
	ErrReplyTooLarge = errors.New("review: the provider's reply is larger than the size limit")
	// ErrRefused is a reply in which the model declined to answer or the provider filtered it.
	ErrRefused = errors.New("review: the provider declined to answer")
	// ErrTruncated is a reply cut off at the token limit, so its JSON is not whole.
	ErrTruncated = errors.New("review: the reply was cut off at the token limit")
)

// StatusError is a response with a status outside 2xx. It holds the provider and the status and nothing the
// provider sent: the body of an error answer is never read into the error.
type StatusError struct {
	// Provider is the provider type, addons.ProviderAnthropic or addons.ProviderOpenAICompatible.
	Provider string
	// Status is the HTTP status code.
	Status int
	// MissingHeader is true for a 400 whose body holds one of the fixed tokens in missingHeaderTokens (OpenCode
	// Go answers a call with no x-opencode-session header that way). It is a fact read from the body, a
	// boolean; no text of the body is kept.
	MissingHeader bool
}

// Error names the provider and the status.
func (e *StatusError) Error() string {
	return fmt.Sprintf("review: provider %s answered HTTP %d", e.Provider, e.Status)
}

// CompletionRequest is one call to a model.
type CompletionRequest struct {
	// Model is the model name the provider expects. Required.
	Model string
	// System is the standing instruction (the rubric and the output schema). May be empty.
	System string
	// User is the text the model works on. Required.
	User string
	// MaxTokens is the limit on the reply, in tokens. Required, above 0.
	MaxTokens int
}

// Completion is a model's reply.
type Completion struct {
	// Text is the reply text. It is raw and unchecked. Empty when Complete returned an error.
	Text string
	// InputTokens and OutputTokens are the counts the provider reported, 0 when it reported none (a local
	// server may not). They are filled when Complete returns ErrRefused, ErrTruncated or ErrBadReply for a
	// reply that was read but held no text (the anthropic empty-text path and the openai no-content path), so a run
	// can count the spend of a call whose reply it cannot use. They are 0 with every other error: a transport
	// error, a non-2xx status, ErrReplyTooLarge, an ErrBadReply for a body that is not the documented JSON, and
	// a request the client refused before it sent anything.
	InputTokens, OutputTokens int
}

// Completer is one call to a language model over HTTP. A Completer is safe for concurrent use.
//
// An error is a failed call. A 429 or a 503 that carries a Retry-After is wrapped with addons.RetryAfter, so a
// job that returns it is backed off for at least that long; errors.As finds the *StatusError inside. A reply
// that arrives but is wrong is an error here only in the cases ErrBadReply, ErrRefused and ErrTruncated name;
// whether the text is the review's JSON is core's to judge. This is not the Provider interface of output.go:
// that one takes the review's Request, and NewProvider adapts a Completer to it.
type Completer interface {
	Complete(ctx context.Context, req CompletionRequest) (Completion, error)
}

// completerProvider is a Completer seen as a Provider.
type completerProvider struct {
	c         Completer
	model     string
	maxTokens int
}

// NewProvider adapts c to the Provider interface for model. A Request is turned into a system text and a user
// text by Prompt; its MaxReplyTokens is the reply limit, or maxTokens when it is 0. The Response carries the
// token counts c reported, with the error too (see Provider), so the run counts the spend of a call it
// cannot use. The error is c's, unchanged: errors.Is finds ErrRefused, ErrTruncated and ErrBadReply, and
// errors.As finds *StatusError and an addons.RetryAfterError. It returns an error for a nil c, a blank model
// or a maxTokens below 1.
func NewProvider(c Completer, model string, maxTokens int) (Provider, error) {
	if c == nil || strings.TrimSpace(model) == "" || maxTokens < 1 {
		return nil, errors.New("review: a provider needs a client, a model name and a reply limit above 0")
	}
	return completerProvider{c: c, model: model, maxTokens: maxTokens}, nil
}

// Review sends req through the Completer and returns its text and token counts.
func (p completerProvider) Review(ctx context.Context, req Request) (Response, error) {
	system, user := Prompt(req)
	limit := req.MaxReplyTokens
	if limit < 1 {
		limit = p.maxTokens
	}
	got, err := p.c.Complete(ctx, CompletionRequest{Model: p.model, System: system, User: user, MaxTokens: limit})
	return Response{Text: got.Text, InputTokens: got.InputTokens, OutputTokens: got.OutputTokens}, err
}

// secret holds a provider key. It prints as hidden under every fmt verb and marshals as null, so a client or a
// struct that holds one and is logged by mistake leaks nothing.
type secret string

// Format prints "<hidden>" under every verb.
func (secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "<hidden>") }

// String returns "<hidden>".
func (secret) String() string { return "<hidden>" }

// GoString returns "<hidden>".
func (secret) GoString() string { return "<hidden>" }

// MarshalJSON returns null.
func (secret) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// NewCompleter returns the client for provider (addons.ProviderAnthropic or addons.ProviderOpenAICompatible)
// that calls baseURL with key through doer. baseURL is the setting's value; see joinURL for how the API path
// is added to it. key may be empty only for a server that needs none (a local one); then no auth header is
// sent. It returns an error for an unknown provider, a nil doer, a base URL that is not an absolute http or
// https URL, or a key with a space or a control character. The error never holds the key. opts change the
// client: see WithSession.
func NewCompleter(provider, baseURL, key string, doer outbound.Doer, opts ...Option) (Completer, error) {
	if doer == nil {
		return nil, errors.New("review: a provider client needs an outbound client")
	}
	for i := 0; i < len(key); i++ {
		if key[i] <= 0x20 || key[i] >= 0x7f {
			return nil, errors.New("review: the provider key holds a space, a control character or a character outside ASCII")
		}
	}
	switch provider {
	case addons.ProviderAnthropic:
		endpoint, err := joinURL(baseURL, "messages")
		if err != nil {
			return nil, err
		}
		b := base{doer: doer, endpoint: endpoint, key: secret(key), provider: provider}
		for _, o := range opts {
			o(&b)
		}
		b.session = "" // the session header is an OpenCode Go matter; this API is sent none
		return &anthropicClient{base: b}, nil
	case addons.ProviderOpenAICompatible:
		endpoint, err := joinURL(baseURL, "chat/completions")
		if err != nil {
			return nil, err
		}
		b := base{doer: doer, endpoint: endpoint, key: secret(key), provider: provider}
		for _, o := range opts {
			o(&b)
		}
		return &openAIClient{base: b}, nil
	}
	return nil, fmt.Errorf("review: unknown provider type %q", provider)
}

// joinURL adds the API path to a base URL. Both providers' paths start with /v1 (/v1/messages,
// /v1/chat/completions), and a base is written either way: https://api.anthropic.com (the setting's default)
// has no /v1, while an OpenAI-compatible server is often given as http://localhost:11434/v1. The rule: trailing
// slashes are dropped from the base path; if the path then ends in /v1, only the last part is added
// ("messages" or "chat/completions"), otherwise /v1/ and the last part. So a base with or without a trailing
// slash, and with or without /v1, reaches the same address. Any query or fragment on the base is dropped, so
// that nothing a person typed after the path is sent. The error is a fixed sentence.
func joinURL(baseURL, last string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("review: the base URL is not an absolute http or https URL")
	}
	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, "/v1") {
		p += "/v1"
	}
	u.Path = p + "/" + last
	u.RawPath = ""
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String(), nil
}

// base is what the two clients share: where to send, with which key, through which Doer.
type base struct {
	doer     outbound.Doer
	endpoint string
	key      secret
	provider string
	// session is the value of the x-opencode-session header, or "" for none.
	session string
}

// Format prints the provider type and nothing else, under every verb. fmt cannot call a method of an
// unexported field, so the secret type alone would not stop a client that is logged by mistake from printing
// its key; the clients embed base, so this method covers them.
func (b base) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "review.Completer{"+b.provider+"}")
}

// fail returns sentinel with the provider's name added. The text holds nothing from a request or a reply.
func (b base) fail(sentinel error) error {
	return fmt.Errorf("%w (provider %s)", sentinel, b.provider)
}

// post sends body as JSON to the endpoint with the extra headers and returns the response body of a 2xx
// answer. A transport error is wrapped with the provider's name (the outbound error names the host, never the
// request). A non-2xx is a *StatusError, wrapped with addons.RetryAfter for a 429 or 503 that has a usable
// Retry-After. A body over MaxProviderBody is ErrReplyTooLarge. Nothing from either body is put in an error:
// the only thing read from an error body is whether a 400 holds a missingHeaderTokens entry, kept as a boolean.
// Every request carries the User-Agent, and the session header when one is set.
func (b base) post(ctx context.Context, header http.Header, body []byte) ([]byte, error) {
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	header.Set("User-Agent", UserAgent())
	if b.session != "" {
		header.Set("x-opencode-session", b.session)
	}
	resp, err := b.doer.Do(ctx, outbound.Request{Method: http.MethodPost, URL: b.endpoint, Header: header, Body: body})
	if err != nil {
		if errors.Is(err, outbound.ErrTooLarge) {
			return nil, b.fail(ErrReplyTooLarge)
		}
		return nil, fmt.Errorf("review: provider %s call failed: %w", b.provider, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		se := &StatusError{Provider: b.provider, Status: resp.StatusCode}
		if resp.StatusCode == http.StatusBadRequest {
			se.MissingHeader = namesMissingHeader(resp.Body)
		}
		var out error = se
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			if d, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
				out = addons.RetryAfter(d, out)
			}
		}
		return nil, out
	}
	if int64(len(resp.Body)) > MaxProviderBody {
		return nil, b.fail(ErrReplyTooLarge)
	}
	return resp.Body, nil
}

// namesMissingHeader reports whether the first maxErrorBodyCheck bytes of an error body hold one of the
// missingHeaderTokens. It returns a boolean only: no part of the body leaves this function.
func namesMissingHeader(body []byte) bool {
	if len(body) > maxErrorBodyCheck {
		body = body[:maxErrorBodyCheck]
	}
	for _, t := range missingHeaderTokens {
		if bytes.Contains(body, t) {
			return true
		}
	}
	return false
}

// parseRetryAfter reads a Retry-After value: a whole number of seconds, or an HTTP date. A past date is 0. It
// reports false for an empty or unreadable value. The result is capped at maxRetryAfter.
func parseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 0 {
			return 0, false
		}
		if n > int64(maxRetryAfter/time.Second) {
			return maxRetryAfter, true
		}
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return min(d, maxRetryAfter), true
	}
	return 0, false
}

// checkRequest refuses a request a provider would refuse anyway, with fixed text.
func checkRequest(req CompletionRequest) error {
	switch {
	case strings.TrimSpace(req.Model) == "":
		return errors.New("review: a model name is required")
	case strings.TrimSpace(req.User) == "":
		return errors.New("review: the user text is empty")
	case req.MaxTokens <= 0:
		return errors.New("review: the token limit must be above 0")
	}
	return nil
}

// anthropicClient is the Messages API client (POST /v1/messages).
type anthropicClient struct{ base }

// Complete sends the request to the Messages API. The key goes in the x-api-key header. The reply's text
// blocks are joined; a stop reason of refusal is ErrRefused and of max_tokens is ErrTruncated, each with the
// counts the provider reported. No text block is ErrBadReply.
func (c *anthropicClient) Complete(ctx context.Context, req CompletionRequest) (Completion, error) {
	if err := checkRequest(req); err != nil {
		return Completion{}, err
	}
	payload := struct {
		Model     string     `json:"model"`
		MaxTokens int        `json:"max_tokens"`
		System    string     `json:"system,omitempty"`
		Messages  []chatTurn `json:"messages"`
	}{Model: req.Model, MaxTokens: req.MaxTokens, System: req.System, Messages: []chatTurn{{Role: "user", Content: req.User}}}
	body, err := json.Marshal(payload)
	if err != nil {
		return Completion{}, errors.New("review: the request could not be encoded")
	}
	h := http.Header{}
	h.Set("anthropic-version", anthropicVersion)
	if c.key != "" {
		h.Set("x-api-key", string(c.key))
	}
	raw, err := c.post(ctx, h, body)
	if err != nil {
		return Completion{}, err
	}
	var reply struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := decodeOne(raw, &reply); err != nil {
		return Completion{}, c.fail(ErrBadReply)
	}
	out := Completion{InputTokens: reply.Usage.InputTokens, OutputTokens: reply.Usage.OutputTokens}
	switch reply.StopReason {
	case "refusal":
		return out, c.fail(ErrRefused)
	case "max_tokens":
		return out, c.fail(ErrTruncated)
	}
	var text strings.Builder
	for _, blk := range reply.Content {
		if blk.Type == "text" {
			text.WriteString(blk.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return out, c.fail(ErrBadReply)
	}
	out.Text = text.String()
	return out, nil
}

// openAIClient is the Chat Completions client (POST /v1/chat/completions).
type openAIClient struct{ base }

// Complete sends the request to a Chat Completions endpoint. The key goes in an Authorization: Bearer header,
// and is left out when empty. The limit is sent as max_tokens, the name gateways and local servers read.
// Of the first choice: a refusal text or a finish reason of content_filter is ErrRefused, a finish reason of
// length is ErrTruncated (each with the counts the provider reported), and no content is ErrBadReply.
func (c *openAIClient) Complete(ctx context.Context, req CompletionRequest) (Completion, error) {
	if err := checkRequest(req); err != nil {
		return Completion{}, err
	}
	turns := make([]chatTurn, 0, 2)
	if req.System != "" {
		turns = append(turns, chatTurn{Role: "system", Content: req.System})
	}
	turns = append(turns, chatTurn{Role: "user", Content: req.User})
	payload := struct {
		Model     string     `json:"model"`
		MaxTokens int        `json:"max_tokens"`
		Messages  []chatTurn `json:"messages"`
	}{Model: req.Model, MaxTokens: req.MaxTokens, Messages: turns}
	body, err := json.Marshal(payload)
	if err != nil {
		return Completion{}, errors.New("review: the request could not be encoded")
	}
	h := http.Header{}
	if c.key != "" {
		h.Set("Authorization", "Bearer "+string(c.key))
	}
	raw, err := c.post(ctx, h, body)
	if err != nil {
		return Completion{}, err
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
				Refusal *string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := decodeOne(raw, &reply); err != nil || len(reply.Choices) == 0 {
		return Completion{}, c.fail(ErrBadReply)
	}
	out := Completion{InputTokens: reply.Usage.PromptTokens, OutputTokens: reply.Usage.CompletionTokens}
	ch := reply.Choices[0]
	if (ch.Message.Refusal != nil && *ch.Message.Refusal != "") || ch.FinishReason == "content_filter" {
		return out, c.fail(ErrRefused)
	}
	if ch.FinishReason == "length" {
		return out, c.fail(ErrTruncated)
	}
	if ch.Message.Content == nil || strings.TrimSpace(*ch.Message.Content) == "" {
		return out, c.fail(ErrBadReply)
	}
	out.Text = *ch.Message.Content
	return out, nil
}

// chatTurn is one message of a chat request, in the shape both APIs share.
type chatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// decodeOne decodes raw as exactly one JSON document into v: trailing data after it is an error. The error
// holds no text of raw.
func decodeOne(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(v); err != nil {
		return errors.New("not JSON of the documented shape")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}
