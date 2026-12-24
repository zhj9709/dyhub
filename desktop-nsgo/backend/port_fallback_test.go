package backend

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestServeFallsBackWhenPortBusy(t *testing.T) {
	busyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port

	t.Setenv("DYHUB_PORT", strconv.Itoa(busyPort))
	t.Setenv("DYHUB_HOST", "127.0.0.1")
	rt := NewRuntime()
	go rt.Serve()
	defer rt.ShutdownBlocking()

	deadline := time.Now().Add(3 * time.Second)
	for {
		snap := rt.Snapshot()
		switch snap.Server.Status {
		case "running":
			if snap.Server.Port == 0 || int(snap.Server.Port) == busyPort {
				t.Fatalf("port = %d, want a random free port other than busy port %d", snap.Server.Port, busyPort)
			}
			if snap.Server.Error != "" {
				t.Fatalf("unexpected server error: %q", snap.Server.Error)
			}
			resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/accounts", snap.Server.Port))
			if err != nil {
				t.Fatalf("fallback server not reachable: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
			}
			return
		case "error":
			t.Fatalf("server failed instead of falling back: %s", snap.Server.Error)
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for server")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
