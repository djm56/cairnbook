// Package smokecheck tests scripts/smoke-check.sh. The script is run by bash against a stub
// cairnbook binary and a stub server on the loopback address, so the tests need no network and no
// install. The stub server records every call it gets, so a test can show the script calls only
// the read endpoints it names.
package smokecheck

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// scriptPath is the script under test, relative to this package.
const scriptPath = "../../scripts/smoke-check.sh"

// testKey is the key the stub server accepts. Its shape is a Cairnbook key's, so the script
// sends it. It is never expected in the script's output.
const testKey = "cairnbook_test_key_0123456789"

// stubBinary stands in for cairnbook. It prints a version, lists doctor in help, runs doctor with
// exit 0, and answers cairnbook mcp's initialize and tools/list requests each as it arrives, as
// the real server does. Like the MCP SDK, it ends the session when stdin closes, and a reply not yet
// sent is lost. STUB_MCP_DELAY, when set, is how many seconds it waits before the tools/list
// reply; "never" means it never sends that reply.
//
// Other switches make one branch of the script fail: STUB_VERSION replaces the version line,
// STUB_NO_DOCTOR=1 leaves doctor out of help, STUB_DOCTOR_EXIT is doctor's exit code,
// STUB_DOCTOR_FAIL is a failing line doctor prints before it exits 1, and
// STUB_MCP_NAME is the serverInfo name mcp gives. Like the real doctor, the stub's doctor reads a
// key from CAIRNBOOK_API_KEY or else ~/.config/cairnbook/client.env, and with one makes its reach
// call, the authenticated POST /v1/agent/task_current.
const stubBinary = `#!/usr/bin/env bash
case "$1" in
  version) echo "${STUB_VERSION:-cairnbook test}" ;;
  help)
    if [ -z "${STUB_NO_DOCTOR:-}" ]; then printf 'Commands:\n  doctor     Check the project file\n'; fi
    ;;
  doctor)
    key="${CAIRNBOOK_API_KEY:-}"
    if [ -z "$key" ] && [ -f "$HOME/.config/cairnbook/client.env" ]; then
      key="$(sed -n 's/^CAIRNBOOK_API_KEY=//p' "$HOME/.config/cairnbook/client.env")"
    fi
    if [ -n "$key" ] && [ -n "${CAIRNBOOK_SERVER:-}" ]; then
      printf '%s\n' "header = \"Authorization: Bearer $key\"" \
        | curl -sS --max-time 5 -K - -X POST -o /dev/null "$CAIRNBOOK_SERVER/v1/agent/task_current" 2>/dev/null || true
    fi
    echo "binary   ok    cairnbook test"
    if [ -n "${STUB_DOCTOR_FAIL:-}" ]; then printf '%s\n' "$STUB_DOCTOR_FAIL"; exit 1; fi
    exit "${STUB_DOCTOR_EXIT:-0}"
    ;;
  mcp)
    while IFS= read -r line; do
      case "$line" in
        *'"method":"initialize"'*)
          echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"'"${STUB_MCP_NAME:-cairnbook}"'","version":"test"}}}'
          ;;
        *'"method":"tools/list"'*)
          case "${STUB_MCP_DELAY:-0}" in
            never) ;;
            *)
              { sleep "${STUB_MCP_DELAY:-0}"; echo '{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}'; } &
              reply=$!
              ;;
          esac
          ;;
      esac
    done
    # stdin closed: the session ends, and a reply still in flight is lost.
    if [ -n "${reply:-}" ]; then kill "$reply" 2>/dev/null; fi
    ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
`

// readEndpoints are the only calls the script may make: the health probe and the one agent read.
var readEndpoints = map[string]bool{
	"GET /healthz":                true,
	"POST /v1/agent/task_current": true,
}

// stubServer is a Cairnbook server stand-in. It answers the health probe, refuses a call with no
// key, accepts testKey with the answer of a call that names no project, and refuses any other
// key. It records each call as "METHOD path".
type stubServer struct {
	mu    sync.Mutex
	calls []string
	auths int
}

// ServeHTTP answers one call of the stub and records it.
func (s *stubServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.calls = append(s.calls, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "" {
		s.auths++
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/healthz":
		fmt.Fprint(w, "{\"status\":\"ok\"}\n")
	case r.Method == http.MethodPost && r.URL.Path == "/v1/agent/task_current":
		auth := r.Header.Get("Authorization")
		switch auth {
		case "":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"kind":"unauthenticated","message":"the request needs a valid API key"}}`)
		case "Bearer " + testKey:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"kind":"invalid","message":"no project"}}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"kind":"unauthenticated","message":"the request needs a valid API key"}}`)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"kind":"no_route","message":"no such call"}}`)
	}
}

// recorded returns the calls the stub has received, in order.
func (s *stubServer) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

// authorized returns how many of the calls carried an Authorization header.
func (s *stubServer) authorized() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auths
}

// setup writes the stub binary into a fresh directory, starts a stub server on the loopback
// address, and returns both, with bash and curl checked. A test that needs curl or bash is skipped
// where either is missing.
func setup(t *testing.T) (binPath string, stub *stubServer, srv *httptest.Server) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on PATH, so the smoke check cannot run")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not on PATH, so the server checks cannot run")
	}
	binPath = filepath.Join(t.TempDir(), "cairnbook")
	if err := os.WriteFile(binPath, []byte(stubBinary), 0o700); err != nil {
		t.Fatal(err)
	}
	stub = &stubServer{}
	srv = httptest.NewServer(stub)
	t.Cleanup(srv.Close)
	return binPath, stub, srv
}

// runScript runs the script with args and env, and returns its output and exit code. env holds
// KEY=value pairs; PATH and HOME are set for the run, and no other variable from the test process
// reaches the script, so CAIRNBOOK_API_KEY and CAIRNBOOK_SERVER are only what a test sets.
func runScript(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, append([]string{scriptPath}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run the script: %v", err)
	}
	return string(out), code
}

// hasStatus reports whether out has a line that starts with status and then the check name.
func hasStatus(out, status, check string) bool {
	re := regexp.MustCompile(`(?m)^` + status + `\s+` + check + `\b`)
	return re.MatchString(out)
}

// TestSmokeCheckPassesAgainstAGoodInstall is the pass case: every check passes, the script exits 0,
// the key is never printed, and the server saw only the two read endpoints.
func TestSmokeCheckPassesAgainstAGoodInstall(t *testing.T) {
	bin, stub, srv := setup(t)
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey}, "--bin", bin, "--server", srv.URL)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	for _, check := range []string{"binary", "version", "doctor", "healthz", "refused", "key", "mcp"} {
		if !hasStatus(out, "PASS", check) {
			t.Errorf("no PASS line for %s\n%s", check, out)
		}
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("a FAIL line in a good run\n%s", out)
	}
	if !strings.Contains(out, "smoke-check: 7 passed, 0 failed, 0 skipped") {
		t.Errorf("summary line not as expected\n%s", out)
	}
	if strings.Contains(out, testKey) {
		t.Errorf("the output prints the API key\n%s", out)
	}
	calls := stub.recorded()
	// doctor's reach call, then the script's healthz, refused and key calls.
	if len(calls) != 4 {
		t.Errorf("the server got %d calls, want 4 (doctor's reach call, healthz, refused, key): %v", len(calls), calls)
	}
	if got := stub.authorized(); got != 2 {
		t.Errorf("the server got %d calls with a key, want 2 (doctor's reach call and the key check)", got)
	}
	for _, c := range calls {
		if !readEndpoints[c] {
			t.Errorf("the script called %q, which is not one of the read endpoints", c)
		}
	}
}

// TestSmokeCheckFailsWhenTheServerIsDown is the server-down case: the server is started and closed,
// so its address refuses connections. healthz and the other server checks fail, and the script
// exits 1.
func TestSmokeCheckFailsWhenTheServerIsDown(t *testing.T) {
	bin, _, srv := setup(t)
	url := srv.URL
	srv.Close()
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey}, "--bin", bin, "--server", url)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "healthz") {
		t.Errorf("no FAIL line for healthz\n%s", out)
	}
	if !hasStatus(out, "FAIL", "refused") {
		t.Errorf("no FAIL line for refused\n%s", out)
	}
	if !strings.Contains(out, "smoke-check:") {
		t.Errorf("no summary line\n%s", out)
	}
}

// TestSmokeCheckSkipsTheKeyChecksWithoutAKey is the missing-key case: the server checks that need
// a key are SKIP, the unauthenticated refusal still runs, and the run is not a failure.
func TestSmokeCheckSkipsTheKeyChecksWithoutAKey(t *testing.T) {
	bin, stub, srv := setup(t)
	out, code := runScript(t, nil, "--bin", bin, "--server", srv.URL)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (a skip is not a failure)\n%s", code, out)
	}
	if !hasStatus(out, "SKIP", "key") {
		t.Errorf("no SKIP line for key\n%s", out)
	}
	if !hasStatus(out, "SKIP", "mcp") {
		t.Errorf("no SKIP line for mcp\n%s", out)
	}
	if !hasStatus(out, "PASS", "refused") {
		t.Errorf("the refusal check did not pass without a key\n%s", out)
	}
	if got := len(stub.recorded()); got != 2 {
		t.Errorf("the server got %d calls without a key, want 2 (healthz, refused): %v", got, stub.recorded())
	}
}

// TestSmokeCheckFailsAKeyTheServerRefuses checks that a key the server does not accept fails the key
// check and names no key in the output.
func TestSmokeCheckFailsAKeyTheServerRefuses(t *testing.T) {
	bin, _, srv := setup(t)
	const wrong = "cairnbook_wrong_key_0123456789"
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + wrong}, "--bin", bin, "--server", srv.URL)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "key") {
		t.Errorf("no FAIL line for key\n%s", out)
	}
	if strings.Contains(out, wrong) {
		t.Errorf("the output prints the key\n%s", out)
	}
}

// TestSmokeCheckFailsWhenTheBinaryIsMissing checks that a binary that is not there fails its check,
// and that the server checks still run.
func TestSmokeCheckFailsWhenTheBinaryIsMissing(t *testing.T) {
	_, _, srv := setup(t)
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey}, "--bin", filepath.Join(t.TempDir(), "no-such-cairnbook"), "--server", srv.URL)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "binary") {
		t.Errorf("no FAIL line for binary\n%s", out)
	}
	if !hasStatus(out, "PASS", "healthz") {
		t.Errorf("the server checks did not run without a binary\n%s", out)
	}
}

// TestSmokeCheckUsageErrorsExitTwo checks that each misuse exits 2, with a message on stderr.
func TestSmokeCheckUsageErrorsExitTwo(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"an unknown flag", []string{"--bogus"}},
		{"a flag with no value", []string{"--server"}},
		{"a server that is not http", []string{"--server", "ftp://example.test"}},
		{"a key given as a flag", []string{"--key", testKey}},
		{"a positional argument", []string{"extra"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runScript(t, nil, tc.args...)
			if code != 2 {
				t.Fatalf("exit = %d, want 2\n%s", code, out)
			}
			if strings.Contains(out, testKey) {
				t.Errorf("the usage error prints the key\n%s", out)
			}
		})
	}
}

// TestSmokeCheckRefusesAServerURLWithUserinfo checks #214: a --server value with userinfo is a
// usage error, exit 2, that names the rule and echoes no part of the value, host included. The
// forms cover a user and password, a user alone, an encoded @, an @ after a stray backslash, an
// empty userinfo, and userinfo followed by a path, query or fragment.
func TestSmokeCheckRefusesAServerURLWithUserinfo(t *testing.T) {
	cases := map[string]string{
		"user and password":     "https://smokeuser:smokepass@host.example.com",
		"user alone":            "https://smokeuser@host.example.com",
		"empty userinfo":        "https://@host.example.com",
		"encoded @":             "https://smokeuser%40host.example.com",
		"encoded @ with a port": "https://smokeuser%40host.example.com:8443",
		"backslash before @":    `https://host.example.com\@host2.example.com`,
		"userinfo then a path":  "http://smokeuser:smokepass@host.example.com/api",
		"userinfo then a query": "http://smokeuser:smokepass@host.example.com?a=b",
		"userinfo then a hash":  "http://smokeuser:smokepass@host.example.com#frag",
	}
	for name, url := range cases {
		t.Run(name, func(t *testing.T) {
			out, code := runScript(t, nil, "--server", url)
			if code != 2 {
				t.Fatalf("exit = %d, want 2\n%s", code, out)
			}
			if !strings.Contains(out, "must not carry credentials") {
				t.Errorf("the message does not name the rule\n%s", out)
			}
			for _, leak := range []string{"smokeuser", "smokepass", "host.example.com", "host2.example.com"} {
				if strings.Contains(out, leak) {
					t.Errorf("the message echoes %q from the value\n%s", leak, out)
				}
			}
		})
	}
}

// TestSmokeCheckAcceptsAnAtSignOutsideTheAuthority checks that the userinfo rule looks at the
// authority only: an @ in the path or the query is not userinfo, so the URL is not refused as a
// usage error. The stub answers 404 for the path, so the run fails its checks (exit 1), not 2.
func TestSmokeCheckAcceptsAnAtSignOutsideTheAuthority(t *testing.T) {
	bin, _, srv := setup(t)
	for name, suffix := range map[string]string{"in the path": "/path@x", "in the query": "?a=b@c"} {
		t.Run(name, func(t *testing.T) {
			out, code := runScript(t, nil, "--bin", bin, "--server", srv.URL+suffix)
			if code == 2 {
				t.Fatalf("exit = 2, the URL was refused as a usage error\n%s", out)
			}
			if strings.Contains(out, "must not carry credentials") {
				t.Errorf("the credentials rule fired on an @ outside the authority\n%s", out)
			}
			if !strings.Contains(out, "smoke-check:") {
				t.Errorf("no summary line: the checks did not run\n%s", out)
			}
		})
	}
}

// TestSmokeCheckHelpNamesTheReadsAndTheKey checks that --help exits 0 and says where the key comes
// from and which endpoints the script reads.
func TestSmokeCheckHelpNamesTheReadsAndTheKey(t *testing.T) {
	out, code := runScript(t, nil, "--help")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	for _, want := range []string{"CAIRNBOOK_API_KEY", "/healthz", "/v1/agent/task_current", "--server URL", "userinfo", "user:pass@", "process list"} {
		if !strings.Contains(out, want) {
			t.Errorf("--help does not mention %q\n%s", want, out)
		}
	}
}

// TestSmokeCheckHelpSaysWhereDoctorAndTheKeyComeFrom checks W2, W3 and W4: the help says doctor needs
// a project directory and what a doctor FAIL outside one means, says that doctor and mcp also read
// client.env while the script's own checks do not, and no longer calls the script read-only.
func TestSmokeCheckHelpSaysWhereDoctorAndTheKeyComeFrom(t *testing.T) {
	out, code := runScript(t, nil, "--help")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	for _, want := range []string{"doctor needs a project directory", ".cairnbook.toml", "doctor exits 1", "~/.config/cairnbook/client.env", "400"} {
		if !strings.Contains(out, want) {
			t.Errorf("--help does not mention %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "read-only") {
		t.Errorf("--help still calls the script read-only\n%s", out)
	}
}

// TestSmokeCheckHeaderDoesNotCallItselfReadOnly checks W2 against the file itself: the header, which
// is the part before the first line of code, makes no read-only claim.
func TestSmokeCheckHeaderDoesNotCallItselfReadOnly(t *testing.T) {
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(src), "set -euo pipefail")
	if strings.Contains(strings.ToLower(header), "read-only") {
		t.Errorf("the script header still calls the script read-only\n%s", header)
	}
}

// TestSmokeCheckNeverEchoesAKeyGivenAsAnArgument checks W1: a key passed in the equals form, in an
// unknown flag, or as a bare argument is refused with exit 2, and the value reaches neither stdout
// nor stderr. The streams are read separately, so a leak to either one is caught.
func TestSmokeCheckNeverEchoesAKeyGivenAsAnArgument(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not on PATH, so the smoke check cannot run")
	}
	cases := map[string][]string{
		"the key in the equals form": {"--key=" + testKey},
		"the key in an unknown flag": {"--keyx=" + testKey},
		"the key as a bare argument": {testKey},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(bash, append([]string{scriptPath}, args...)...)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("run = %v, want exit 2\nstdout: %s\nstderr: %s", runErr, stdout.String(), stderr.String())
			}
			if strings.Contains(stdout.String(), testKey) {
				t.Errorf("stdout prints the key\n%s", stdout.String())
			}
			if strings.Contains(stderr.String(), testKey) {
				t.Errorf("stderr prints the key\n%s", stderr.String())
			}
		})
	}
}

// TestSmokeCheckKeyNeedsA400 checks S1: a key answer of kind invalid is not enough by itself. A
// server that answers 200 with kind invalid fails the key check.
func TestSmokeCheckKeyNeedsA400(t *testing.T) {
	bin, _, _ := setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"error":{"kind":"invalid","message":"no project"}}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"kind":"unauthenticated","message":"the request needs a valid API key"}}`)
	}))
	t.Cleanup(srv.Close)
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey}, "--bin", bin, "--server", srv.URL)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "key") {
		t.Errorf("a 200 with kind invalid passed the key check; want FAIL\n%s", out)
	}
	if hasStatus(out, "PASS", "key") {
		t.Errorf("the key check passed without a 400\n%s", out)
	}
}

// doctorFailStub is a cairnbook binary whose doctor fails its project check, as it does when run outside
// a project directory. Its reach and key lines are absent, so the only failing line is the project one.
const doctorFailStub = `#!/usr/bin/env bash
case "$1" in
  version) echo "cairnbook test" ;;
  help) printf 'Commands:\n  doctor     Check the project file\n' ;;
  doctor)
    printf 'binary   ok    cairnbook test\nproject  fail  no .cairnbook.toml found above the working directory\n'
    exit 1
    ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
`

// TestSmokeCheckDoctorFailOutsideAProjectIsFail checks W3, the choice made: a doctor that fails its
// project check outside a project directory makes the script's doctor line FAIL, with the failing
// project line in the detail. It is not SKIP, because the script cannot tell a missing project from a
// broken .cairnbook.toml, and a SKIP would hide the second.
func TestSmokeCheckDoctorFailOutsideAProjectIsFail(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on PATH, so the smoke check cannot run")
	}
	bin := filepath.Join(t.TempDir(), "cairnbook")
	if err := os.WriteFile(bin, []byte(doctorFailStub), 0o700); err != nil {
		t.Fatal(err)
	}
	out, code := runScript(t, nil, "--bin", bin)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "doctor") {
		t.Errorf("no FAIL line for doctor\n%s", out)
	}
	if hasStatus(out, "SKIP", "doctor") {
		t.Errorf("doctor was SKIPped; a project FAIL must stay FAIL\n%s", out)
	}
	if !strings.Contains(out, "no .cairnbook.toml found above the working directory") {
		t.Errorf("the doctor FAIL does not name the failing project line\n%s", out)
	}
}

// TestSmokeCheckWaitsForALateMCPReply is the slow-host case: the tools/list reply comes two
// seconds after the request, later than the fixed one-second wait the check once had. The check
// reads until both replies arrive, so it passes.
func TestSmokeCheckWaitsForALateMCPReply(t *testing.T) {
	bin, _, srv := setup(t)
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey, "STUB_MCP_DELAY=2"}, "--bin", bin, "--server", srv.URL)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	if !hasStatus(out, "PASS", "mcp") {
		t.Errorf("no PASS line for mcp with a late reply\n%s", out)
	}
}

// TestSmokeCheckMCPGivesUpAfterItsWait is the no-reply case: cairnbook mcp answers initialize but
// never tools/list. The check stops waiting after its five seconds, closes stdin, and reports FAIL
// naming the wait, rather than hanging.
func TestSmokeCheckMCPGivesUpAfterItsWait(t *testing.T) {
	bin, _, srv := setup(t)
	start := time.Now()
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey, "STUB_MCP_DELAY=never"}, "--bin", bin, "--server", srv.URL)
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("the run took %s; the mcp check should give up after about 5s", elapsed)
	}
	if code != 1 {
		t.Errorf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "mcp") || !strings.Contains(out, "within 5s") {
		t.Errorf("no FAIL line for mcp naming the wait\n%s", out)
	}
}

// TestSmokeCheckFailsEachLocalBranch covers the local and mcp branches the stub can show: a
// version line that is not "cairnbook <version>", a doctor exit other than 0 or 1, a binary with
// no doctor verb, and an mcp reply from a server that is not cairnbook. Each gives its line, and
// no other check fails.
func TestSmokeCheckFailsEachLocalBranch(t *testing.T) {
	cases := []struct {
		name, env, status, check, detail string
		exit                             int
	}{
		{"version", "STUB_VERSION=something else 1.0", "FAIL", "version", "did not print 'cairnbook <version>': something else 1.0", 1},
		{"doctor exit 3", "STUB_DOCTOR_EXIT=3", "FAIL", "doctor", "exit 3", 1},
		{"no doctor verb", "STUB_NO_DOCTOR=1", "SKIP", "doctor", "does not list a doctor verb", 0},
		{"mcp from another server", "STUB_MCP_NAME=other", "FAIL", "mcp", "did not answer initialize and tools/list", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, _, srv := setup(t)
			out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey, tc.env}, "--bin", bin, "--server", srv.URL)
			if code != tc.exit {
				t.Errorf("exit = %d, want %d\n%s", code, tc.exit, out)
			}
			if !hasStatus(out, tc.status, tc.check) || !strings.Contains(out, tc.detail) {
				t.Errorf("no %s line for %s with %q\n%s", tc.status, tc.check, tc.detail, out)
			}
			want := 0
			if tc.status == "FAIL" {
				want = 1
			}
			if n := len(regexp.MustCompile(`(?m)^FAIL`).FindAllString(out, -1)); n != want {
				t.Errorf("%d FAIL lines, want %d\n%s", n, want, out)
			}
		})
	}
}

// TestSmokeCheckFailsEachServerAnswer covers the server answers that fail a check while the server
// is up: healthz answering 503, or 200 without status ok; and a call with no key that the server
// does not refuse with 401 unauthenticated.
func TestSmokeCheckFailsEachServerAnswer(t *testing.T) {
	cases := []struct {
		name, check, detail string
		answer              func(w http.ResponseWriter)
	}{
		{"healthz 503", "healthz", "GET /healthz answered 503, not 200 with status ok", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"status":"starting"}`)
		}},
		{"healthz 200 without ok", "healthz", "GET /healthz answered 200, not 200 with status ok", func(w http.ResponseWriter) {
			fmt.Fprint(w, `{"status":"starting"}`)
		}},
		{"no key answered 200", "refused", "with no key answered 200, not 401 unauthenticated", func(w http.ResponseWriter) {
			fmt.Fprint(w, `{"task":null}`)
		}},
		{"no key answered 401 with another kind", "refused", "with no key answered 401, not 401 unauthenticated", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"kind":"refused","message":"no"}}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, stub, _ := setup(t)
			// The case answers the call its check makes with no key; the stub answers the rest.
			path := "/healthz"
			if tc.check == "refused" {
				path = "/v1/agent/task_current"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == path && r.Header.Get("Authorization") == "" {
					tc.answer(w)
					return
				}
				stub.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey}, "--bin", bin, "--server", srv.URL)
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, out)
			}
			if !hasStatus(out, "FAIL", tc.check) || !strings.Contains(out, tc.detail) {
				t.Errorf("no FAIL line for %s with %q\n%s", tc.check, tc.detail, out)
			}
		})
	}
}

// TestSmokeCheckRefusesAMalformedKeyWithoutSendingIt checks the key's shape test: a value that is
// not a Cairnbook key, here one that would add a line to curl's config, fails the key check and is
// neither sent by the script nor printed.
func TestSmokeCheckRefusesAMalformedKeyWithoutSendingIt(t *testing.T) {
	bin, stub, srv := setup(t)
	const bad = "cairnbook_x\nurl = http://example.invalid/"
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + bad, "STUB_NO_DOCTOR=1"}, "--bin", bin, "--server", srv.URL)
	if code != 1 {
		t.Errorf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "key") || !strings.Contains(out, "is not a Cairnbook key") {
		t.Errorf("no FAIL line for key naming the shape\n%s", out)
	}
	if strings.Contains(out, "example.invalid") {
		t.Errorf("the output prints the key\n%s", out)
	}
	// doctor is left out, so every call with a key would be the script's own.
	if got := stub.authorized(); got != 0 {
		t.Errorf("the server got %d calls with a key, want 0: the script sent the malformed key", got)
	}
}

// TestSmokeCheckWithoutCurl is the curl-missing case: PATH holds the tools the script uses but not
// curl. healthz fails naming curl, refused and key are skipped, and the local checks and mcp,
// which need no curl, still pass.
func TestSmokeCheckWithoutCurl(t *testing.T) {
	bin, stub, srv := setup(t)
	dir := t.TempDir()
	for _, tool := range []string{"bash", "env", "grep", "sed", "awk", "tr", "cat", "rm", "sleep", "mktemp", "mkfifo"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	out, code := runScript(t, []string{"PATH=" + dir, "CAIRNBOOK_API_KEY=" + testKey}, "--bin", bin, "--server", srv.URL)
	if code != 1 {
		t.Errorf("exit = %d, want 1\n%s", code, out)
	}
	if !hasStatus(out, "FAIL", "healthz") || !strings.Contains(out, "curl is not installed; the server checks need it") {
		t.Errorf("no FAIL line for healthz naming curl\n%s", out)
	}
	for _, check := range []string{"refused", "key"} {
		if !hasStatus(out, "SKIP", check) {
			t.Errorf("no SKIP line for %s\n%s", check, out)
		}
	}
	for _, check := range []string{"binary", "version", "doctor", "mcp"} {
		if !hasStatus(out, "PASS", check) {
			t.Errorf("no PASS line for %s\n%s", check, out)
		}
	}
	if got := len(stub.recorded()); got != 0 {
		t.Errorf("the server got %d calls without curl, want 0: %v", got, stub.recorded())
	}
}

// TestSmokeCheckWithAKeyOnlyInClientEnv is the client.env case: CAIRNBOOK_API_KEY is unset and the
// key is in ~/.config/cairnbook/client.env under a temporary HOME. The script's own key and mcp
// checks read the environment only, so they SKIP. cairnbook doctor reads the file, so its reach
// call is the one authenticated call the server gets, as the script's header says. The key is
// never printed.
func TestSmokeCheckWithAKeyOnlyInClientEnv(t *testing.T) {
	bin, stub, srv := setup(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "cairnbook")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client.env"), []byte("CAIRNBOOK_API_KEY="+testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := runScript(t, []string{"HOME=" + home}, "--bin", bin, "--server", srv.URL)
	if code != 0 {
		t.Errorf("exit = %d, want 0 (a skip is not a failure)\n%s", code, out)
	}
	for _, check := range []string{"key", "mcp"} {
		if !hasStatus(out, "SKIP", check) {
			t.Errorf("no SKIP line for %s with the key only in client.env\n%s", check, out)
		}
	}
	// The SKIP lines say what the script read, and that client.env may still hold a key. They
	// do not say there is no key, or that cairnbook mcp cannot start, which is false here (#215).
	for _, line := range strings.Split(out, "\n") {
		if !hasStatus(line, "SKIP", "key") && !hasStatus(line, "SKIP", "mcp") {
			continue
		}
		if !strings.Contains(line, "reads the key from it only") || !strings.Contains(line, "~/.config/cairnbook/client.env") {
			t.Errorf("the SKIP line does not say the script reads CAIRNBOOK_API_KEY only and name client.env: %s", line)
		}
		for _, wrong := range []string{"no authenticated call was made", "will not start without one"} {
			if strings.Contains(line, wrong) {
				t.Errorf("the SKIP line says %q, which is false with a key in client.env: %s", wrong, line)
			}
		}
	}
	for _, check := range []string{"binary", "version", "doctor", "healthz", "refused"} {
		if !hasStatus(out, "PASS", check) {
			t.Errorf("no PASS line for %s\n%s", check, out)
		}
	}
	if !strings.Contains(out, "smoke-check: 5 passed, 0 failed, 2 skipped") {
		t.Errorf("summary line not as expected\n%s", out)
	}
	if strings.Contains(out, testKey) {
		t.Errorf("the output prints the key from client.env\n%s", out)
	}
	if got := stub.authorized(); got != 1 {
		t.Errorf("the server got %d calls with a key, want 1: doctor's reach call with the client.env key", got)
	}
}

// TestSmokeCheckDoctorFailNamesWhereItRan checks #216: a doctor FAIL from its project, server or
// key line says that line is about where and how the script ran, not the binary. A reach FAIL,
// which is about the server, carries no such note.
func TestSmokeCheckDoctorFailNamesWhereItRan(t *testing.T) {
	const hint = "is about where and how this ran, not the binary"
	cases := []struct {
		name, line string
		hint       bool
	}{
		{"key", "key      fail  missing: set CAIRNBOOK_API_KEY, or write it to ~/.config/cairnbook/client.env", true},
		{"server", "server   fail  no server: run `cairnbook init` in the project to write one, or set CAIRNBOOK_SERVER", true},
		{"project", "project  fail  no project: run `cairnbook init`", true},
		{"reach", "reach    fail  the server refused the API key", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, _, srv := setup(t)
			out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey, "STUB_DOCTOR_FAIL=" + tc.line}, "--bin", bin, "--server", srv.URL)
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, out)
			}
			if !hasStatus(out, "FAIL", "doctor") || !strings.Contains(out, tc.line) {
				t.Errorf("no FAIL line for doctor naming %q\n%s", tc.line, out)
			}
			if got := strings.Contains(out, hint); got != tc.hint {
				t.Errorf("the doctor FAIL carries the where-it-ran note: %v, want %v\n%s", got, tc.hint, out)
			}
		})
	}
}

// TestSmokeCheckHelpNamesEachDoctorCause checks #216 against --help: it names every doctor line
// that can fail the doctor check, project, server, key and reach, says reach is skipped when the
// server or key fails, and says which lines are about where the script ran.
func TestSmokeCheckHelpNamesEachDoctorCause(t *testing.T) {
	out, code := runScript(t, nil, "--help")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	for _, cause := range []string{"project", "server", "key", "reach"} {
		if !regexp.MustCompile(`(?m)^  ` + cause + `\s+\S`).MatchString(out) {
			t.Errorf("--help has no row for the doctor %s line\n%s", cause, out)
		}
	}
	for _, want := range []string{
		"a project directory, a server and a key",
		"It is skipped,\n           not failed, when the server or key line fails",
		"A project, server or key line is about where and how the script ran, not about the binary",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("--help does not say %q\n%s", want, out)
		}
	}
}

// TestSmokeCheckDoctorReachesItsOwnServerWithoutServerFlag checks #217: with no --server, the
// script's server checks SKIP, yet doctor still calls the server CAIRNBOOK_SERVER names, with
// the key. --help says so, so an operator knows where the key goes.
func TestSmokeCheckDoctorReachesItsOwnServerWithoutServerFlag(t *testing.T) {
	bin, stub, srv := setup(t)
	out, code := runScript(t, []string{"CAIRNBOOK_API_KEY=" + testKey, "CAIRNBOOK_SERVER=" + srv.URL}, "--bin", bin)
	if code != 0 {
		t.Errorf("exit = %d, want 0\n%s", code, out)
	}
	for _, check := range []string{"healthz", "refused", "key", "mcp"} {
		if !hasStatus(out, "SKIP", check) {
			t.Errorf("no SKIP line for %s without --server\n%s", check, out)
		}
	}
	if got := stub.authorized(); got != 1 {
		t.Errorf("the server got %d calls with a key, want 1: doctor's reach call to the server CAIRNBOOK_SERVER names", got)
	}
	help, _ := runScript(t, nil, "--help")
	for _, want := range []string{
		"doctor is not only local",
		"without --server, the one CAIRNBOOK_SERVER in the environment\nnames, or else the server key of the nearest .cairnbook.toml",
		"a run with no --server still\nsends the key to that server",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("--help does not say %q\n%s", want, help)
		}
	}
}
