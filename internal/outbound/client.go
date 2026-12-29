// Package outbound is the HTTP client the server uses for any call that leaves the host,
// such as a request to an AI provider (PLAN M6.8 item 2, DESIGN §8.1). An admin sets
// the base URL, so the server becomes a client of an address a person typed, and the
// usual request-forgery rules apply. The Client enforces them in one place:
//
//   - HTTPS is required. Clear-text http is allowed only to loopback or to a private
//     address the caller allowed (Options.AllowPrivate).
//   - Redirects are never followed. A redirect is an error.
//   - The address is checked after DNS resolution, on the address that is dialled, so a
//     name that resolves to a link-local, cloud-metadata, unspecified, multicast or
//     reserved address is refused, and so is a private address the caller did not allow.
//     Link-local and metadata addresses cannot be allowed.
//   - A well-known NAT64 address (64:ff9b::/96) is dialled as itself, to the gateway, so it
//     gets no allowance: one that carries a blocked, loopback or private IPv4 address is
//     refused. Every address in the local-use prefix 64:ff9b:1::/48 is refused as reserved,
//     because the client cannot know where such a network puts the IPv4 address. A network's
//     own NAT64 prefix, if it is neither of these, cannot be known to the client and is
//     judged as an ordinary public address.
//   - The whole call, body read included, has a time limit, and the response has a size
//     limit that is an error and not a silent cut. The limit counts decompressed bytes: the
//     client drops a caller's Accept-Encoding and Range headers, so net/http asks for gzip
//     itself and undoes it before the limit is applied. A response that still names a
//     content encoding other than identity afterwards (deflate, br, or anything unasked) is
//     refused, so no body is returned that the caller would have to decompress. A HEAD
//     request is the exception: it has no body, net/http does not ask for gzip on it, and
//     neither the size limit nor the encoding check applies, so its Content-Length and
//     Content-Encoding headers are returned as the server sent them. The
//     response headers have their own limit, DefaultMaxHeaderBytes.
//   - An error never holds a request body, a header value or a key.
//
// The package has no caller in this build. It knows nothing about add-ons: that an
// add-on that is off makes no call (CONTRACT item 94) is the caller's rule, which the
// caller tests through the Doer interface with a fake.
package outbound

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// DefaultTimeout bounds a whole call, body read included, when Options.Timeout is 0. A
// model can take a while to answer, so it is longer than the 30 seconds of internal/client.
const DefaultTimeout = 60 * time.Second

// DefaultMaxResponseBytes caps a response body when Options.MaxResponseBytes is 0.
const DefaultMaxResponseBytes int64 = 4 << 20

// DefaultMaxHeaderBytes caps the response headers. net/http's own default is 10 MiB, which
// would let a hostile server hold one call open on far more header than body.
const DefaultMaxHeaderBytes int64 = 64 << 10

// ErrRedirect is returned when the server answers with a redirect. It is never followed:
// the next address was not checked, and a followed redirect could carry a key to it.
var ErrRedirect = errors.New("the server answered with a redirect, which is not followed")

// ErrTooLarge is returned when a response body is larger than the size limit.
var ErrTooLarge = errors.New("the response is larger than the size limit")

// ErrContentEncoding is returned when the response still carries a Content-Encoding other than
// identity after net/http has finished: an encoding the client did not ask for and cannot undo.
var ErrContentEncoding = errors.New("the response has a content encoding the client cannot decode")

// ErrTimeout is returned when the call took longer than the time limit.
var ErrTimeout = errors.New("the call took longer than the time limit")

// Request is one outbound call. The Client reads it and never changes it.
type Request struct {
	Method string      // an HTTP method; "" means GET
	URL    string      // an absolute http or https URL, with no user name or password
	Header http.Header // sent as given, except Accept-Encoding and Range, which are removed; values are never put in an error
	Body   []byte      // sent as given; never put in an error; nil sends none
}

// Response is the answer to a Request: the whole body, already read within the size limit.
// A status outside 2xx is not an error here; the caller decides what it means (a 429
// with Retry-After, for example, is read from Header).
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Doer is what a caller of this package depends on. A caller takes a Doer, not a *Client,
// so a test can substitute a fake that records every call.
type Doer interface {
	// Do sends req and returns the whole response, or an error that holds no request body,
	// header value or key.
	Do(ctx context.Context, req Request) (*Response, error)
}

// Options configures New. The zero value is a valid, strict client: no private address is
// allowed, with DefaultTimeout and DefaultMaxResponseBytes.
type Options struct {
	// AllowPrivate lists the private ranges the client may call, by name or address, over
	// http or https. Each prefix must lie inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16,
	// 100.64.0.0/10 or fc00::/7. Loopback needs no entry. Nothing is allowed by default.
	AllowPrivate []netip.Prefix
	// MaxResponseBytes is the largest response body read. 0 means DefaultMaxResponseBytes;
	// a negative value is refused.
	MaxResponseBytes int64
	// Timeout bounds a whole call. 0 means DefaultTimeout; a negative value is refused.
	Timeout time.Duration
	// RootCAs, when not nil, is the set of certificate authorities trusted for https, in
	// place of the system's. It is for a provider behind a private authority, and for tests.
	RootCAs *x509.CertPool
	// LookupIP resolves a host name. nil means the system resolver. It is a hook for tests
	// and for a caller with its own resolver; its answers get the same address checks.
	LookupIP func(ctx context.Context, host string) ([]netip.Addr, error)

	// dialFunc, when not nil, replaces the final connect, after every address check has
	// passed. It is unexported so that only this package's tests can set it: a test uses
	// it to prove that a refused address never reaches a dial, with no network involved.
	dialFunc func(ctx context.Context, network, address string) (net.Conn, error)
}

// Client sends Requests under the rules in the package comment. Build one with New. It is
// safe for concurrent use.
type Client struct {
	https   *http.Client
	http    *http.Client
	timeout time.Duration
	max     int64
}

var _ Doer = (*Client)(nil)

// New returns a Client for opts, or an error when opts is invalid: a negative limit, or an
// AllowPrivate prefix outside the private ranges.
func New(opts Options) (*Client, error) {
	if opts.Timeout < 0 || opts.MaxResponseBytes < 0 {
		return nil, errors.New("outbound: the time limit and the size limit must not be negative")
	}
	if err := validateAllow(opts.AllowPrivate); err != nil {
		return nil, err
	}
	c := &Client{timeout: opts.Timeout, max: opts.MaxResponseBytes}
	if c.timeout == 0 {
		c.timeout = DefaultTimeout
	}
	if c.max == 0 {
		c.max = DefaultMaxResponseBytes
	}
	allow := append([]netip.Prefix(nil), opts.AllowPrivate...)
	c.https = newHTTPClient(policy{allow: allow}, opts)
	c.http = newHTTPClient(policy{allow: allow, plaintext: true}, opts)
	return c, nil
}

// refuseRedirects is the CheckRedirect of both clients: a redirect is handed back as the
// answer, and Do turns it into ErrRedirect.
func refuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// newHTTPClient builds the http.Client for one scheme, with its address policy in the dialer.
// One client per scheme, so the dialer knows whether the connection is clear text without
// reading it from the request.
func newHTTPClient(p policy, opts Options) *http.Client {
	lookup := opts.LookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	dialer := &net.Dialer{ControlContext: p.control}
	connect := dialer.DialContext
	if opts.dialFunc != nil {
		connect = opts.dialFunc
	}
	tr := &http.Transport{
		// No proxy: an environment proxy would dial the proxy, not the checked address,
		// and the checks below would judge the wrong host.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return p.dial(ctx, connect, lookup, network, addr)
		},
		MaxResponseHeaderBytes: DefaultMaxHeaderBytes,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: opts.RootCAs},
		ForceAttemptHTTP2:      true,
		// One call at a time to a host, rarely: no pool to keep, and no idle connection
		// to outlive a change of the allow list or of the answer of a name.
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: tr, CheckRedirect: refuseRedirects}
}

// dial resolves the host of addr, applies the policy to every address in the answer, and
// dials the addresses by number, in order, until one connects. If any address in the
// answer is refused, the whole answer is refused, so a mixed answer cannot be used to reach
// its bad half. Dialling the number and not the name means no second lookup happens, so a
// name that changes its answer between a check and a connect (a DNS rebind) cannot slip past.
func (p policy) dial(ctx context.Context, connect func(context.Context, string, string) (net.Conn, error), lookup func(context.Context, string) ([]netip.Addr, error), network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if ip, perr := netip.ParseAddr(host); perr == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = lookup(ctx, host); err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no address found for %s", host)
	}
	for _, ip := range ips {
		if err := p.check(ip); err != nil {
			return nil, err
		}
	}
	var last error
	for _, ip := range ips {
		conn, err := connect(ctx, network, net.JoinHostPort(ip.WithZone("").String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

// control is the net.Dialer hook that runs on the socket just before connect. It judges the
// address the operating system is about to connect to, a second, independent look at the
// address dial checked, so a mistake in one of the two does not open the other.
func (p policy) control(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, "the address to connect to could not be read")
	}
	return p.check(ap.Addr())
}

// Do sends req and returns the whole response.
//
// It returns an error wrapping ErrInsecureScheme (clear text to a host that is not on
// loopback or allowed), ErrBlockedAddress (a refused address), ErrRedirect (any redirect),
// ErrTooLarge (a body over the size limit) or ErrTimeout (the time limit passed), or the
// context's error when ctx ended first, or the network's error otherwise. A status outside
// 2xx is returned as a Response, not an error. The error names the host and never holds the
// request body, a header value, a user name or password, or the rest of the URL.
//
// The size limit is on decompressed bytes. Any Accept-Encoding or Range header in req.Header
// is dropped, not sent: either one makes net/http stop decompressing, and the limit would
// count compressed bytes. net/http then asks for gzip itself and undoes it. If the response
// still names a Content-Encoding other than identity (deflate or br, which net/http never
// undoes, or any encoding the server sends unasked), Do returns ErrContentEncoding and
// reads no body, so a body that comes back is never one the caller must decode. A HEAD
// response is exempt from this check and from the size limit, Content-Length included, as
// it has no body; net/http does not ask for gzip on a HEAD either.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	u, err := url.Parse(req.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		// The parse error would quote the URL, which may carry a key in its query.
		return nil, errors.New("outbound: the URL is not an absolute http or https URL")
	}
	if u.User != nil {
		return nil, errors.New("outbound: the URL must not carry a user name or password")
	}
	host := u.Hostname()
	hc := c.https
	if u.Scheme == "http" {
		hc = c.http
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}

	tctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	hreq, err := http.NewRequestWithContext(tctx, method, u.String(), body)
	if err != nil {
		return nil, errors.New("outbound: the request could not be built (check the method)")
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			hreq.Header.Add(k, v)
		}
	}
	// Dropped, not refused: with the header absent, net/http requests gzip itself and
	// decompresses the answer, so the size limit below always sees decompressed bytes.
	hreq.Header.Del("Accept-Encoding")
	// Dropped too: net/http decompresses only when the request has no Range header, and a
	// ranged answer is a fragment no caller here wants, so the header is removed as above.
	hreq.Header.Del("Range")

	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, failure(err, host, ctx, tctx, c.timeout)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
		return nil, fmt.Errorf("outbound: request to %s failed: %w", host, ErrRedirect)
	}
	if method != http.MethodHead && compressed(resp.Header) {
		// net/http has already undone gzip and removed the header, so any value left is an
		// encoding nobody asked for and nothing here can undo. Only the encoding is named:
		// it is the server's word, but never a request value. HEAD has no body to cap.
		return nil, fmt.Errorf("outbound: request to %s failed: %w (%q)", host, ErrContentEncoding, resp.Header.Get("Content-Encoding"))
	}
	// A HEAD response carries a Content-Length that describes the body a GET would have had, and no body
	// at all, so there is nothing to cap and the header must not fail the call.
	if method != http.MethodHead && resp.ContentLength > c.max {
		return nil, fmt.Errorf("outbound: request to %s failed: %w (%d bytes allowed)", host, ErrTooLarge, c.max)
	}
	// Read one byte past the limit: that byte is how a body of exactly the limit is told
	// from one that is larger, and nothing beyond it is read.
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.max+1))
	if err != nil {
		return nil, failure(err, host, ctx, tctx, c.timeout)
	}
	if int64(len(data)) > c.max {
		return nil, fmt.Errorf("outbound: request to %s failed: %w (%d bytes allowed)", host, ErrTooLarge, c.max)
	}
	return &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

// compressed reports whether h still names a content encoding other than identity, that
// is, a body the client has not decompressed and so cannot hold to the size limit.
func compressed(h http.Header) bool {
	for _, v := range h.Values("Content-Encoding") {
		for _, enc := range strings.Split(v, ",") {
			if e := strings.TrimSpace(enc); e != "" && !strings.EqualFold(e, "identity") {
				return true
			}
		}
	}
	return false
}

// failure turns an error from net/http into one safe to log. net/http wraps a failure in a
// *url.Error that quotes the whole URL, query included, so it is unwrapped and the host is
// named instead. A time limit becomes ErrTimeout; an end of the caller's own context stays
// the context's error.
func failure(err error, host string, parent, tctx context.Context, limit time.Duration) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if parent.Err() != nil {
		return fmt.Errorf("outbound: request to %s stopped: %w", host, parent.Err())
	}
	if tctx.Err() != nil {
		return fmt.Errorf("outbound: request to %s failed: %w (%s)", host, ErrTimeout, limit)
	}
	return fmt.Errorf("outbound: request to %s failed: %w", host, err)
}
