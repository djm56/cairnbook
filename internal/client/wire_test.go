package client_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/client"
	"github.com/djm56/cairnbook/internal/core"
)

// TestUnknownRouteIsNoRoute checks that a client whose base URL has a path the
// server does not serve gets the kind no_route, and a message that names its own
// base URL and tells the caller to check it. A missing entity is not_found, and is
// tested in the api package.
func TestUnknownRouteIsNoRoute(t *testing.T) {
	srv := httptest.NewServer(api.Handler(newLocal(t), api.UnauthenticatedHeaderCaller, nil))
	t.Cleanup(srv.Close)
	base := srv.URL + "/cairnbook"
	c, err := client.New(base, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.TaskCurrent(agentCtx())
	if got := core.KindOf(err); got != api.KindNoRoute {
		t.Fatalf("kind %q (err %v), want no_route", got, err)
	}
	if !strings.Contains(err.Error(), "check the server base URL") || !strings.Contains(err.Error(), base) {
		t.Errorf("error %q does not name the base URL %s and tell the caller to check it", err, base)
	}
	if want := base + api.Prefix + api.RouteTaskCurrent; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not name the path the client sent, %s", err, want)
	}
}

// TestNonCairnbookNotFoundNamesTheBaseURL checks #121: a 404 whose body is not a cairnbook answer, such
// as a reverse proxy's page, names the base URL the client was given and says the body was not a
// cairnbook answer, as the no_route message does, and it has the kind no_route, so the CLI exits 7 and
// not 1 (#195). It is the client's text, so it is not a ServerError. The base URL is named for that 404
// only: a 500 with the same kind of body keeps the plain message (see the next test).
func TestNonCairnbookNotFoundNamesTheBaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<html><body>Proxy: no such page</body></html>"))
	}))
	t.Cleanup(srv.Close)
	base := srv.URL + "/wrong"
	c, err := client.New(base, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.TaskCurrent(agentCtx())
	if err == nil {
		t.Fatal("a 404 from a non-cairnbook server gave no error")
	}
	if !strings.Contains(err.Error(), "not a cairnbook answer") || !strings.Contains(err.Error(), base) {
		t.Errorf("error %q does not say the body was not a cairnbook answer, or does not name the base URL %s", err, base)
	}
	if core.KindOf(err) != api.KindNoRoute {
		t.Errorf("a non-cairnbook 404 read as kind %q, want no_route", core.KindOf(err))
	}
	var se *client.ServerError
	if errors.As(err, &se) {
		t.Errorf("a non-cairnbook 404, whose message the client writes, is marked as server text: %v", err)
	}
}

// TestNonCairnbookServerErrorDoesNotNameTheBaseURL checks that a 500 with a non-cairnbook body keeps the
// plain message that names the route and the status, and not the base-URL message of a 404.
func TestNonCairnbookServerErrorDoesNotNameTheBaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("<html>boom</html>"))
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.TaskCurrent(agentCtx())
	if err == nil || strings.Contains(err.Error(), "not a cairnbook answer") {
		t.Errorf("a 500 gave error %v, want the plain status message", err)
	}
}

// TestCallSendsJSONContentType checks that a call sends its body as
// application/json, the type the server requires (DESIGN §5.4).
func TestCallSendsJSONContentType(t *testing.T) {
	seen := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Content-Type")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.TaskCurrent(agentCtx()); err != nil {
		t.Fatalf("TaskCurrent: %v", err)
	}
	if got := <-seen; got != "application/json" {
		t.Errorf("Content-Type %q, want application/json", got)
	}
}

// TestClientIgnoresExtraResponseFields checks the rule that a server may add a
// response field without a new prefix (DESIGN §5.4): an answer with fields the
// client does not know, at the top level and inside a known object, decodes into
// the result as if they were not there.
func TestClientIgnoresExtraResponseFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"task":{"id":"task-20261031-01","added_later":"x"},"added_later":[1,2],"added_object":{"a":true}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.TaskCurrent(agentCtx())
	if err != nil {
		t.Fatalf("an answer with extra fields failed: %v", err)
	}
	if res.Task == nil || res.Task.ID != "task-20261031-01" {
		t.Errorf("result %+v, want the known task id", res)
	}
}

// TestUnknownWireKindIsAPlainError checks that a wire kind this client does not
// know reaches it as a plain error, not a core.Error, so adding a wire kind is a
// compatible change (DESIGN §5.4). The error names the route and the status.
func TestUnknownWireKindIsAPlainError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"kind":"quota_exceeded","message":"a kind this client was not written for"}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.TaskCurrent(agentCtx())
	if err == nil {
		t.Fatal("no error from a failed call")
	}
	if kind := core.KindOf(err); kind != "" {
		t.Errorf("an unknown kind read as kind %q, want none", kind)
	}
	if !strings.Contains(err.Error(), "HTTP 422") || !strings.Contains(err.Error(), api.RouteTaskCurrent) {
		t.Errorf("error %q does not name the route and the status", err)
	}
}

// TestViewerWriteKeepsTheKindReadOnly checks #195: a 403 read_only answer reaches the caller with its kind,
// as a ServerError carrying the server's message, so the CLI exits 10 and not 1.
func TestViewerWriteKeepsTheKindReadOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"kind":"read_only","message":"a viewer key does not write"}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.TaskStart(agentCtx(), core.TaskStartRequest{Title: "t", Goal: "g"})
	var se *client.ServerError
	if !errors.As(err, &se) || core.KindOf(err) != api.KindReadOnly || se.Err.Message != "a viewer key does not write" {
		t.Errorf("a 403 read_only arrived as %T %v (kind %q), want a ServerError of kind read_only with the server's message", err, err, core.KindOf(err))
	}
}
