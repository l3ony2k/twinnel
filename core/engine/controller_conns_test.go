package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestHTTPControllerReusesConnections: a status look per HTTPController
// (what currentController makes on every call) must not open a new
// connection each time. A Transport per request left every keep-alive
// connection open for good and ran the machine out of ephemeral ports.
func TestHTTPControllerReusesConnections(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"v1.19.0"}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	for i := 0; i < 50; i++ {
		c := &HTTPController{Addr: srv.Listener.Addr().String()}
		if _, err := c.Version(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := conns.Load(); n > 2 {
		t.Fatalf("50 sequential requests opened %d connections, want at most 2", n)
	}
}
