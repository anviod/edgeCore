package ice104

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/anviod/IEC-60870-5-104/asdu"
	"github.com/anviod/IEC-60870-5-104/slave"
)

// listenSlave starts a test slave on the given address and returns its server
// plus a stop function.
func listenSlave(t *testing.T, addr string, handler *testSlaveHandler) (*slave.Slave, net.Listener, func()) {
	t.Helper()
	srv := slave.NewSlave(handler)
	params := *asdu.ParamsWide
	srv.SetParams(&params)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen %s: %v", addr, err)
	}
	go func() { _ = srv.ServeContext(context.Background(), ln) }()
	for i := 0; i < 100; i++ {
		if srv.IsListening() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return srv, ln, func() { _ = srv.Close() }
}
