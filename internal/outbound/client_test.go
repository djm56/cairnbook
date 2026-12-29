package outbound

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeLookup returns a LookupIP hook that answers from names, and fails for any other name.
// The calls counter, when not nil, counts lookups.
func fakeLookup(names map[string][]string, calls *atomic.Int32) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if calls != nil {
			calls.Add(1)
		}
		answer, ok := names[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		var out []netip.Addr
		for _, s := range answer {
			out = append(out, netip.MustParseAddr(s))
		}
		return out, nil
	}
}

// mustNew builds a Client or fails the test.
func mustNew(t *testing.T, o Options) *Client {
	t.Helper()
	c, err := New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// trusting returns options that trust the certificate of a test TLS server.
func trusting(srv *httptest.Server) Options {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return Options{RootCAs: pool}
}

// errDialReached is what the hook of noDial returns: a dial got past the address checks.
var errDialReached = errors.New("test: a dial reached past the address check")

// noDial makes o fail the test, at once and without the network, if any dial gets past the
// address checks. A broken rule then fails fast with a clear message, instead of waiting
// for a real connection to time out (or, worse, making one).
func noDial(t *testing.T, o Options) Options {
	t.Helper()
	o.dialFunc = func(_ context.Context, network, address string) (net.Conn, error) {
		t.Errorf("a dial to %s %s got past the address check", network, address)
		return nil, errDialReached
	}
	return o
}

// ok answers 200 "ok".
func ok(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }

func TestLoopbackAllowedOverHTTPAndHTTPS(t *testing.T) {
	var gotMethod, gotAuth, gotBody string
	h := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotMethod, gotAuth, gotBody = r.Method, r.Header.Get("Authorization"), string(b)
		_, _ = io.WriteString(w, "ok")
	}
	plain := httptest.NewServer(http.HandlerFunc(h))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(h))
	defer secure.Close()

	for name, tc := range map[string]struct {
		url  string
		opts Options
	}{
		"http to loopback":  {plain.URL + "/x", Options{}},
		"https to loopback": {secure.URL + "/x", trusting(secure)},
	} {
		t.Run(name, func(t *testing.T) {
			c := mustNew(t, tc.opts)
			resp, err := c.Do(context.Background(), Request{
				Method: "POST", URL: tc.url,
				Header: http.Header{"Authorization": {"Bearer k"}},
				Body:   []byte("hello"),
			})
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			if resp.StatusCode != 200 || string(resp.Body) != "ok" {
				t.Fatalf("got %d %q", resp.StatusCode, resp.Body)
			}
			if gotMethod != "POST" || gotAuth != "Bearer k" || gotBody != "hello" {
				t.Fatalf("server saw %q %q %q", gotMethod, gotAuth, gotBody)
			}
		})
	}

	t.Run("a name that resolves to loopback", func(t *testing.T) {
		u, _ := url.Parse(plain.URL)
		c := mustNew(t, Options{LookupIP: fakeLookup(map[string][]string{"svc.test": {"127.0.0.1"}}, nil)})
		if _, err := c.Do(context.Background(), Request{URL: "http://svc.test:" + u.Port() + "/"}); err != nil {
			t.Fatalf("Do: %v", err)
		}
	})
}

func TestHTTPSRequiredExceptLoopbackAndAllowedPrivate(t *testing.T) {
	lookup := fakeLookup(map[string][]string{"provider.test": {"93.184.216.34"}}, nil)
	c := mustNew(t, noDial(t, Options{LookupIP: lookup}))
	for _, u := range []string{"http://provider.test/v1", "http://93.184.216.34/v1", "http://[2606:2800:220:1::1]/v1"} {
		_, err := c.Do(context.Background(), Request{URL: u})
		if !errors.Is(err, ErrInsecureScheme) {
			t.Errorf("%s: want ErrInsecureScheme, got %v", u, err)
		}
	}

	// The rule itself, for private addresses, without dialling one.
	cases := []struct {
		name      string
		ip        string
		allow     []string
		plaintext bool
		want      error // nil, ErrBlockedAddress or ErrInsecureScheme
	}{
		{"public over tls", "93.184.216.34", nil, false, nil},
		{"public over http", "93.184.216.34", nil, true, ErrInsecureScheme},
		{"loopback over http", "127.0.0.1", nil, true, nil},
		{"loopback v6 over http", "::1", nil, true, nil},
		{"mapped loopback over http", "::ffff:127.0.0.1", nil, true, nil},
		{"private, not allowed, tls", "10.0.0.5", nil, false, ErrBlockedAddress},
		{"private, not allowed, http", "192.168.1.9", nil, true, ErrBlockedAddress},
		{"private, other prefix allowed", "10.0.0.5", []string{"192.168.0.0/16"}, true, ErrBlockedAddress},
		{"private, allowed, http", "10.0.0.5", []string{"10.0.0.0/8"}, true, nil},
		{"private, allowed, tls", "172.16.4.4", []string{"172.16.0.0/12"}, false, nil},
		{"unique-local, allowed", "fd12:3456::1", []string{"fc00::/7"}, true, nil},
		// A NAT64 address is dialled as itself, to the gateway: no allowance through it.
		{"nat64 with loopback inside, http", "64:ff9b::7f00:1", nil, true, ErrBlockedAddress},
		{"nat64 with loopback inside, tls", "64:ff9b::7f00:1", nil, false, ErrBlockedAddress},
		{"nat64 with allowed private inside", "64:ff9b::a00:5", []string{"10.0.0.0/8"}, true, ErrBlockedAddress},
		{"nat64 with private inside, not allowed", "64:ff9b::a00:5", nil, false, ErrBlockedAddress},
		{"nat64 with public inside, tls", "64:ff9b::5db8:d822", nil, false, nil},
		{"nat64 with public inside, http", "64:ff9b::5db8:d822", nil, true, ErrInsecureScheme},
		// Every address in the local-use prefix 64:ff9b:1::/48 is refused as reserved, whatever
		// it might carry and however its operator cut the prefix.
		{"local-use nat64, public IPv4 in the /48 layout", "64:ff9b:1:5db8:d8:2200::", nil, false, ErrBlockedAddress},
		{"local-use nat64, private IPv4 in the /64 layout", "64:ff9b:1:5db8:c0:a801:100:0", []string{"192.168.0.0/16"}, true, ErrBlockedAddress},
		{"local-use nat64, malformed (reserved byte set)", "64:ff9b:1:5db8:ffff:2200::", nil, false, ErrBlockedAddress},
		{"local-use nat64, public IPv4 in the last bytes", "64:ff9b:1:5db8:d8:2200:5db8:d822", nil, false, ErrBlockedAddress},
		{"local-use nat64, last address of the /48", "64:ff9b:1:ffff:ffff:ffff:ffff:ffff", nil, false, ErrBlockedAddress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var allow []netip.Prefix
			for _, s := range tc.allow {
				allow = append(allow, netip.MustParsePrefix(s))
			}
			got := policy{allow: allow, plaintext: tc.plaintext}.check(netip.MustParseAddr(tc.ip))
			if tc.want == nil && got != nil || tc.want != nil && !errors.Is(got, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, got)
			}
		})
	}
}

// TestAllowsClearText: the exported check gives the client's own answer for clear text: loopback always; a
// private address only inside the allowed prefixes; never a public, link-local or metadata address.
func TestAllowsClearText(t *testing.T) {
	allow := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}
	cases := map[string]bool{
		"127.0.0.1": true, "::1": true, "192.168.1.10": true, "192.168.2.10": false, "10.0.0.1": false,
		"8.8.8.8": false, "169.254.169.254": false, "::ffff:192.168.1.10": true,
	}
	for s, want := range cases {
		if got := AllowsClearText(netip.MustParseAddr(s), allow); got != want {
			t.Errorf("AllowsClearText(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestRedirectRefused(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		ok(w, nil)
	}))
	defer target.Close()
	for _, code := range []int{301, 302, 303, 307, 308} {
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/next", code)
		}))
		c := mustNew(t, Options{})
		_, err := c.Do(context.Background(), Request{URL: redirector.URL + "/start", Header: http.Header{"Authorization": {"Bearer k"}}})
		redirector.Close()
		if !errors.Is(err, ErrRedirect) {
			t.Errorf("status %d: want ErrRedirect, got %v", code, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the redirect target was called %d times", n)
	}
}

func TestSizeCap(t *testing.T) {
	// Sized: Content-Length is known. Chunked: it is not, so the read path decides.
	for _, chunked := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body := strings.Repeat("x", 100)
			if !chunked {
				w.Header().Set("Content-Length", "100")
				_, _ = io.WriteString(w, body)
				return
			}
			_, _ = io.WriteString(w, body[:50])
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, body[50:])
		}))
		atLimit := mustNew(t, Options{MaxResponseBytes: 100})
		resp, err := atLimit.Do(context.Background(), Request{URL: srv.URL})
		if err != nil || len(resp.Body) != 100 {
			t.Errorf("chunked=%v: a body of exactly the limit: %v, %v", chunked, resp, err)
		}
		over := mustNew(t, Options{MaxResponseBytes: 99})
		if _, err := over.Do(context.Background(), Request{URL: srv.URL}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("chunked=%v: a body over the limit: want ErrTooLarge, got %v", chunked, err)
		}
		srv.Close()
	}
}

// TestHeaderSizeCap: a server that sends more header than DefaultMaxHeaderBytes is refused,
// and one that sends a normal header is not.
func TestHeaderSizeCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			w.Header().Set("X-Filler", strings.Repeat("h", int(DefaultMaxHeaderBytes)+1024))
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	c := mustNew(t, Options{Timeout: 5 * time.Second})
	if resp, err := c.Do(context.Background(), Request{URL: srv.URL + "/small"}); err != nil || string(resp.Body) != "ok" {
		t.Fatalf("a small header: %v, %v", resp, err)
	}
	_, err := c.Do(context.Background(), Request{URL: srv.URL + "/big"})
	if err == nil || !strings.Contains(err.Error(), "exceeded") || errors.Is(err, ErrTimeout) {
		t.Fatalf("an oversized header: want a header-size error, got %v", err)
	}
}

// TestSizeCapCountsDecompressedBytes: the body cap applies to the bytes after gzip is
// undone, so a small compressed body cannot expand past the cap.
func TestSizeCapCountsDecompressedBytes(t *testing.T) {
	const capBytes = 1000
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = zw.Write([]byte(strings.Repeat("a", 50*capBytes)))
	_ = zw.Close()
	if packed.Len() >= capBytes {
		t.Fatalf("the test body does not compress under the cap: %d bytes", packed.Len())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(packed.Bytes())
	}))
	defer srv.Close()
	_, err := mustNew(t, Options{MaxResponseBytes: capBytes}).Do(context.Background(), Request{URL: srv.URL})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a gzip body that expands past the cap: want ErrTooLarge, got %v", err)
	}
	// The same body is fine when the cap is above its decompressed size.
	resp, err := mustNew(t, Options{MaxResponseBytes: 100 * capBytes}).Do(context.Background(), Request{URL: srv.URL})
	if err != nil || len(resp.Body) != 50*capBytes {
		t.Fatalf("a gzip body under the cap: %v, %v", resp, err)
	}
}

// TestCallerAcceptEncodingCannotBypassSizeCap: a caller that sets Accept-Encoding would make
// net/http stop decompressing, so the cap would count compressed bytes. The client drops the
// header, so a gzip body that expands past the cap is still refused.
func TestCallerAcceptEncodingCannotBypassSizeCap(t *testing.T) {
	const capBytes = 1000
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = zw.Write([]byte(strings.Repeat("a", 50*capBytes)))
	_ = zw.Close()
	if packed.Len() >= capBytes {
		t.Fatalf("the test body does not compress under the cap: %d bytes", packed.Len())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Compress only for a client that asked for it, as a real server would.
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			_, _ = io.WriteString(w, "plain")
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(packed.Bytes())
	}))
	defer srv.Close()
	_, err := mustNew(t, Options{MaxResponseBytes: capBytes}).Do(context.Background(), Request{
		URL:    srv.URL,
		Header: http.Header{"Accept-Encoding": {"gzip"}},
	})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a caller-set Accept-Encoding with a gzip body past the cap: want ErrTooLarge, got %v", err)
	}
}

// TestCallerRangeCannotBypassSizeCap: a Range header, like Accept-Encoding, stops net/http
// decompressing. The client drops it, so the gzip body is decompressed and capped.
func TestCallerRangeCannotBypassSizeCap(t *testing.T) {
	const capBytes = 1000
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = zw.Write([]byte(strings.Repeat("a", 50*capBytes)))
	_ = zw.Close()
	if packed.Len() >= capBytes {
		t.Fatalf("the test body does not compress under the cap: %d bytes", packed.Len())
	}
	var sawRange atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			sawRange.Store(true)
		}
		// Compress for a client that asked for gzip or sent a Range, so the body is gzip
		// whichever way the client behaves.
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(packed.Bytes())
	}))
	defer srv.Close()
	_, err := mustNew(t, Options{MaxResponseBytes: capBytes}).Do(context.Background(), Request{
		URL:    srv.URL,
		Header: http.Header{"Range": {"bytes=0-"}},
	})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a caller-set Range with a gzip body past the cap: want ErrTooLarge, got %v", err)
	}
	if sawRange.Load() {
		t.Fatal("the Range header reached the server")
	}
}

// TestHeadIsNotCappedOrEncodingChecked: a HEAD answer names the Content-Length and Content-Encoding of the
// body a GET would get and carries no body, so neither the size limit nor the encoding check applies to it. The
// same server refuses the same headers on a GET.
func TestHeadIsNotCappedOrEncodingChecked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Header().Set("Content-Encoding", "br")
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, strings.Repeat("x", 1000))
		}
	}))
	defer srv.Close()
	c := mustNew(t, Options{MaxResponseBytes: 100})

	resp, err := c.Do(context.Background(), Request{Method: http.MethodHead, URL: srv.URL})
	if err != nil {
		t.Fatalf("HEAD over the limit: want a response, got %v", err)
	}
	if resp.StatusCode != http.StatusOK || len(resp.Body) != 0 {
		t.Errorf("HEAD: status %d with %d body bytes, want 200 and none", resp.StatusCode, len(resp.Body))
	}
	if _, err := c.Do(context.Background(), Request{URL: srv.URL}); !errors.Is(err, ErrContentEncoding) {
		t.Errorf("GET with the same headers: want ErrContentEncoding, got %v", err)
	}
	// With an identity encoding, a GET over the limit is still ErrTooLarge: only HEAD is exempt.
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, strings.Repeat("x", 1000))
	}))
	defer big.Close()
	if _, err := c.Do(context.Background(), Request{URL: big.URL}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("GET over the limit: want ErrTooLarge, got %v", err)
	}
}

// TestUnaskedContentEncodingRefused: net/http undoes only gzip it asked for, so a server that
// sends br or deflate unasked is refused, and the error names the host and the encoding only.
func TestUnaskedContentEncodingRefused(t *testing.T) {
	for _, enc := range []string{"br", "deflate", "gzip, br", "zstd"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", enc)
			_, _ = io.WriteString(w, "not really compressed")
		}))
		_, err := mustNew(t, Options{}).Do(context.Background(), Request{URL: srv.URL + "/secret?key=abc"})
		srv.Close()
		if !errors.Is(err, ErrContentEncoding) {
			t.Errorf("Content-Encoding %q: want ErrContentEncoding, got %v", enc, err)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "abc") {
			t.Errorf("Content-Encoding %q: the error holds the path or query: %v", enc, err)
		}
	}
}

// TestPlainAndGzipStillWork: no encoding, identity and net/http's own gzip all pass.
func TestPlainAndGzipStillWork(t *testing.T) {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = zw.Write([]byte("hello"))
	_ = zw.Close()
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){
		"plain": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") },
		"identity": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "identity")
			_, _ = io.WriteString(w, "hello")
		},
		"gzip": func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				_, _ = io.WriteString(w, "hello")
				return
			}
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(packed.Bytes())
		},
	} {
		srv := httptest.NewServer(http.HandlerFunc(h))
		resp, err := mustNew(t, Options{}).Do(context.Background(), Request{URL: srv.URL})
		srv.Close()
		if err != nil || string(resp.Body) != "hello" {
			t.Errorf("%s: %v, %v", name, resp, err)
		}
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	c := mustNew(t, Options{Timeout: 100 * time.Millisecond})
	start := time.Now()
	_, err := c.Do(context.Background(), Request{URL: srv.URL})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("want ErrTimeout, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
}

func TestCallerContextEndIsNotATimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, err := mustNew(t, Options{}).Do(ctx, Request{URL: srv.URL})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestResolvedAddressRefused(t *testing.T) {
	cases := []struct {
		name  string
		ips   []string
		allow []string
	}{
		{"metadata v4", []string{"169.254.169.254"}, nil},
		{"link-local v4", []string{"169.254.1.1"}, nil},
		{"link-local v6", []string{"fe80::1"}, nil},
		{"metadata v6, even with unique-local allowed", []string{"fd00:ec2::254"}, []string{"fc00::/7"}},
		{"alibaba metadata, even with shared space allowed", []string{"100.100.100.200"}, []string{"100.64.0.0/10"}},
		{"azure wireserver", []string{"168.63.129.16"}, nil},
		{"metadata mapped into v6", []string{"::ffff:169.254.169.254"}, nil},
		{"metadata through nat64", []string{"64:ff9b::a9fe:a9fe"}, nil},
		{"loopback through nat64", []string{"64:ff9b::7f00:1"}, nil},
		{"private through nat64, even when allowed", []string{"64:ff9b::a00:5"}, []string{"10.0.0.0/8"}},
		{"local-use nat64, any address", []string{"64:ff9b:1:5db8:d8:2200::"}, nil},
		{"unspecified v4", []string{"0.0.0.0"}, nil},
		{"unspecified v6", []string{"::"}, nil},
		{"this-network", []string{"0.1.2.3"}, nil},
		{"multicast", []string{"224.0.0.1"}, nil},
		{"broadcast", []string{"255.255.255.255"}, nil},
		{"private, not allowed", []string{"10.0.0.5"}, nil},
		{"private v6, not allowed", []string{"fd12::1"}, nil},
		{"a bad address hidden among good ones", []string{"127.0.0.1", "169.254.169.254"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var allow []netip.Prefix
			for _, s := range tc.allow {
				allow = append(allow, netip.MustParsePrefix(s))
			}
			c := mustNew(t, noDial(t, Options{AllowPrivate: allow, LookupIP: fakeLookup(map[string][]string{"api.test": tc.ips}, nil)}))
			for _, u := range []string{"https://api.test/v1", "http://api.test/v1"} {
				if _, err := c.Do(context.Background(), Request{URL: u}); !errors.Is(err, ErrBlockedAddress) {
					t.Errorf("%s: want ErrBlockedAddress, got %v", u, err)
				}
			}
		})
	}

	t.Run("a literal address", func(t *testing.T) {
		c := mustNew(t, noDial(t, Options{}))
		for _, u := range []string{"https://169.254.169.254/latest/meta-data/", "https://[fd00:ec2::254]/", "https://[fe80::1]/"} {
			if _, err := c.Do(context.Background(), Request{URL: u}); !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("%s: want ErrBlockedAddress, got %v", u, err)
			}
		}
	})
}

// TestRebindIsNotSeen: the name is looked up once, and the answer that was checked is the
// address dialled. A second lookup would get the metadata address the hook returns next.
func TestRebindIsNotSeen(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(ok))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	var calls atomic.Int32
	answers := [][]netip.Addr{
		{netip.MustParseAddr("127.0.0.1")},
		{netip.MustParseAddr("169.254.169.254")},
	}
	o := trusting(srv)
	o.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		n := int(calls.Add(1)) - 1
		return answers[min(n, len(answers)-1)], nil
	}
	// example.com is a name the test server's certificate is valid for.
	resp, err := mustNew(t, o).Do(context.Background(), Request{URL: "https://example.com:" + u.Port() + "/"})
	if err != nil || string(resp.Body) != "ok" {
		t.Fatalf("Do: %v %v", resp, err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("the name was looked up %d times", n)
	}
}

// TestControlRefusesTheSocketAddress: the second check, on the address the system connects to.
func TestControlRefusesTheSocketAddress(t *testing.T) {
	p := policy{}
	for _, a := range []string{"169.254.169.254:80", "[fe80::1]:443", "[fd00:ec2::254]:80", "10.0.0.5:443"} {
		if err := p.control(context.Background(), "tcp", a, nil); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: want ErrBlockedAddress, got %v", a, err)
		}
	}
	if err := p.control(context.Background(), "tcp", "127.0.0.1:80", nil); err != nil {
		t.Errorf("loopback refused: %v", err)
	}
	if err := p.control(context.Background(), "tcp", "not an address", nil); !errors.Is(err, ErrBlockedAddress) {
		t.Errorf("an unreadable address: want ErrBlockedAddress, got %v", err)
	}
}

func TestNon2xxIsAResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "17")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	resp, err := mustNew(t, Options{}).Do(context.Background(), Request{URL: srv.URL})
	if err != nil || resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "17" {
		t.Fatalf("got %v, %v", resp, err)
	}
}

func TestNewRefusesBadOptions(t *testing.T) {
	for _, o := range []Options{
		{Timeout: -1},
		{MaxResponseBytes: -1},
		{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")}},
		{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}},
		{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/4")}},
		{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("::/0")}},
		{AllowPrivate: []netip.Prefix{{}}},
	} {
		if _, err := New(o); err == nil {
			t.Errorf("New(%+v) did not fail", o)
		}
	}
	for _, p := range []string{"10.1.0.0/16", "172.20.0.5/32", "192.168.0.0/16", "100.64.0.0/10", "fd00::/8"} {
		if _, err := New(Options{AllowPrivate: []netip.Prefix{netip.MustParsePrefix(p)}}); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
}

func TestMalformedRequestsRefused(t *testing.T) {
	c := mustNew(t, Options{})
	for _, u := range []string{"", "/relative", "ftp://x.test/", "https://", "https://user:pw@x.test/", "http://%zz"} {
		if _, err := c.Do(context.Background(), Request{URL: u}); err == nil {
			t.Errorf("%q did not fail", u)
		}
	}
	if _, err := c.Do(context.Background(), Request{Method: "BAD METHOD", URL: "https://x.test/"}); err == nil {
		t.Error("a bad method did not fail")
	}
}

// TestErrorsHoldNoSecrets runs every failure the client has and checks that none of the
// error texts carries the key in a header, the request body, or the URL's query or password.
func TestErrorsHoldNoSecrets(t *testing.T) {
	const keyVal, bodyVal, queryVal, passVal = "sk-header-secret-1", "body-secret-2", "query-secret-3", "pw-secret-4"
	hdr := http.Header{"Authorization": {"Bearer " + keyVal}}
	body := []byte(`{"prompt":"` + bodyVal + `"}`)

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere?k="+keyVal, http.StatusFound)
	}))
	defer redirector.Close()
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("y", 64))
	}))
	defer big.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The body is read first: the server notices a closed connection only after that.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()
	dead := httptest.NewServer(http.HandlerFunc(ok))
	deadURL := dead.URL
	dead.Close() // nothing listens here any more: connection refused
	tlsOnly := httptest.NewTLSServer(http.HandlerFunc(ok))
	defer tlsOnly.Close()

	meta := fakeLookup(map[string][]string{"meta.test": {"169.254.169.254"}, "pub.test": {"93.184.216.34"}}, nil)
	cases := map[string]struct {
		opts Options
		url  string
	}{
		"redirect":        {Options{}, redirector.URL + "/p?token=" + queryVal},
		"too large":       {Options{MaxResponseBytes: 8}, big.URL + "/p?token=" + queryVal},
		"timeout":         {Options{Timeout: 80 * time.Millisecond}, slow.URL + "/p?token=" + queryVal},
		"refused":         {Options{}, deadURL + "/p?token=" + queryVal},
		"blocked":         {noDial(t, Options{LookupIP: meta}), "https://meta.test/p?token=" + queryVal},
		"insecure":        {noDial(t, Options{LookupIP: meta}), "http://pub.test/p?token=" + queryVal},
		"password":        {Options{}, "https://user:" + passVal + "@pub.test/p?token=" + queryVal},
		"bad certificate": {Options{}, tlsOnly.URL + "/p?token=" + queryVal},
		"bad url":         {Options{}, "http://%zz/p?token=" + queryVal},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := mustNew(t, tc.opts).Do(context.Background(), Request{Method: "POST", URL: tc.url, Header: hdr, Body: body})
			if err == nil {
				t.Fatal("no error")
			}
			for _, secret := range []string{keyVal, bodyVal, queryVal, passVal, "Bearer"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error holds %q: %v", secret, err)
				}
			}
		})
	}
}
