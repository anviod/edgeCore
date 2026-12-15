//go:build integration

package ice104

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/anviod/edgeCore/internal/model"
	"github.com/stretchr/testify/require"
)

// TestReconnectAfterSlaveRestart verifies that the library master re-dials
// after the slave drops the TCP session, and that the driver recovers.
func TestReconnectAfterSlaveRestart(t *testing.T) {
	// slave #1
	addr, _, stop := startTestSlaveOn(t, "127.0.0.1:0")
	t.Logf("slave listening on %s", addr)

	d := NewICE104Driver().(*ICE104Driver)
	require.NoError(t, d.Init(model.DriverConfig{
		ChannelID: "ch-reconnect",
		Config: map[string]any{
			"ip": hostOf(addr), "port": portOf(addr),
			"commonAddress": 1,
			"t0":            3, "t1": 5, "t2": 2, "t3": 5,
			"generalCallInterval": 0, "clockSyncInterval": 0,
			"retryInterval": 300,
		},
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	require.NoError(t, d.Connect(ctx))
	require.True(t, d.transport.IsConnected())

	// kill the slave
	stop()
	time.Sleep(300 * time.Millisecond)
	require.False(t, d.transport.IsConnected(), "session should drop after slave stop")

	// slave #2 on the SAME port
	handler2, stop2 := startTestSlaveOnAddr(t, addr)
	defer stop2()
	_ = handler2

	// library master should re-dial automatically
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if d.transport.IsConnected() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.True(t, d.transport.IsConnected(), "master should auto-reconnect to restarted slave")

	// and collection should work again
	values, err := d.ReadPoints(ctx, []model.Point{newTestPoint("sp-1", "1", "M_SP_NA_1", "BOOL")})
	require.NoError(t, err)
	require.Equal(t, "Good", values["sp-1"].Quality)
}

func hostOf(addr string) string {
	h, _, _ := net.SplitHostPort(addr)
	return h
}

func startTestSlaveOn(t *testing.T, addr string) (string, *testSlaveHandler, func()) {
	t.Helper()
	handler := newTestSlaveHandler()
	srv, ln, stop := listenSlave(t, addr, handler)
	_ = srv
	return ln.Addr().String(), handler, stop
}

func startTestSlaveOnAddr(t *testing.T, addr string) (*testSlaveHandler, func()) {
	t.Helper()
	handler := newTestSlaveHandler()
	_, _, stop := listenSlave(t, addr, handler)
	return handler, stop
}

// TestSessionSurvivesConnectCtxCancel reproduces the edgeCore call pattern:
// the channel manager cancels the connect context right after Connect
// returns. The session must survive (its lifetime is owned by the driver).
func TestSessionSurvivesConnectCtxCancel(t *testing.T) {
	addr, _, stop := startTestSlaveOn(t, "127.0.0.1:0")
	defer stop()

	d := NewICE104Driver().(*ICE104Driver)
	require.NoError(t, d.Init(model.DriverConfig{
		ChannelID: "ch-ctxcancel",
		Config: map[string]any{
			"ip": hostOf(addr), "port": portOf(addr),
			"commonAddress": 1,
			"t0":            3, "t1": 5, "t2": 2, "t3": 5,
			"generalCallInterval": 0, "clockSyncInterval": 0,
		},
	}))

	connectCtx, cancel := context.WithCancel(context.Background())
	require.NoError(t, d.Connect(connectCtx))
	cancel() // edgeCore cancels immediately after Connect returns

	// give any (buggy) teardown a moment to act
	time.Sleep(500 * time.Millisecond)
	require.True(t, d.transport.IsConnected(),
		"session must survive the connect-context cancellation")

	values, err := d.ReadPoints(context.Background(),
		[]model.Point{newTestPoint("sp-1", "1", "M_SP_NA_1", "BOOL")})
	require.NoError(t, err)
	require.Equal(t, "Good", values["sp-1"].Quality)
}

// TestConcurrentConnectSingleSession reproduces the startup race where the
// channel manager calls Connect twice concurrently; exactly one live session
// must survive and collection must work.
func TestConcurrentConnectSingleSession(t *testing.T) {
	addr, _, stop := startTestSlaveOn(t, "127.0.0.1:0")
	defer stop()

	d := NewICE104Driver().(*ICE104Driver)
	require.NoError(t, d.Init(model.DriverConfig{
		ChannelID: "ch-race",
		Config: map[string]any{
			"ip": hostOf(addr), "port": portOf(addr),
			"commonAddress": 1,
			"t0":            3, "t1": 5, "t2": 2, "t3": 5,
			"generalCallInterval": 0, "clockSyncInterval": 0,
		},
	}))

	const n = 4
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			errs <- d.Connect(ctx)
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Logf("connect attempt error (expected for losers): %v", err)
		}
	}

	time.Sleep(300 * time.Millisecond)
	require.True(t, d.transport.IsConnected(), "a live session must survive concurrent connects")

	values, err := d.ReadPoints(context.Background(),
		[]model.Point{newTestPoint("sp-1", "1", "M_SP_NA_1", "BOOL")})
	require.NoError(t, err)
	require.Equal(t, "Good", values["sp-1"].Quality)
}
