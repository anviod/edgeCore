package ice104

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/anviod/IEC-60870-5-104/asdu"
	"github.com/anviod/IEC-60870-5-104/slave"
	"github.com/anviod/edgeCore/internal/driver"
	"github.com/anviod/edgeCore/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testSlaveHandler is a minimal IEC 104 controlled station used for the
// loopback unit tests. It answers station interrogation with a fixed set of
// points and mirrors control commands with an activation confirmation.
type testSlaveHandler struct {
	slave.NoopHandler

	mu        sync.Mutex
	selected  map[uint32]bool
	lastSCS   map[uint32]bool
	lastDCO   map[uint32]int
	lastFloat map[uint32]float32
	lastStep  map[uint32]int
	lastBits  map[uint32]uint32
}

func newTestSlaveHandler() *testSlaveHandler {
	return &testSlaveHandler{
		selected:  map[uint32]bool{},
		lastSCS:   map[uint32]bool{},
		lastDCO:   map[uint32]int{},
		lastFloat: map[uint32]float32{},
		lastStep:  map[uint32]int{},
		lastBits:  map[uint32]uint32{},
	}
}

func (h *testSlaveHandler) InterrogationHandler(c asdu.Connect, a *asdu.ASDU, _ asdu.QualifierOfInterrogation) error {
	if err := a.SendReplyMirror(c, asdu.ActivationCon); err != nil {
		return err
	}
	coa := asdu.CauseOfTransmission{Cause: asdu.InterrogatedByStation}
	ca := a.CommonAddr
	if err := asdu.Single(c, false, coa, ca, asdu.SinglePointInfo{Ioa: 1, Value: true}); err != nil {
		return err
	}
	if err := asdu.MeasuredValueFloat(c, false, coa, ca,
		asdu.MeasuredValueFloatInfo{Ioa: 100, Value: 42.5}); err != nil {
		return err
	}
	if err := asdu.MeasuredValueScaled(c, false, coa, ca,
		asdu.MeasuredValueScaledInfo{Ioa: 101, Value: -5}); err != nil {
		return err
	}
	if err := asdu.Step(c, false, coa, ca,
		asdu.StepPositionInfo{Ioa: 102, Value: asdu.StepPosition{Val: 7}}); err != nil {
		return err
	}
	if err := asdu.BitString32(c, false, coa, ca,
		asdu.BitString32Info{Ioa: 103, Value: 0xDEADBEEF}); err != nil {
		return err
	}
	return a.SendReplyMirror(c, asdu.ActivationTerm)
}

func (h *testSlaveHandler) ClockSyncHandler(c asdu.Connect, a *asdu.ASDU, _ time.Time) error {
	return a.SendReplyMirror(c, asdu.ActivationCon)
}

func (h *testSlaveHandler) ASDUHandler(c asdu.Connect, a *asdu.ASDU) error {
	if a.Coa.Cause != asdu.Activation {
		return nil
	}
	switch a.Type {
	case asdu.C_SC_NA_1:
		info := a.GetSingleCmd()
		h.mu.Lock()
		if info.Qoc.InSelect {
			h.selected[uint32(info.Ioa)] = true
		} else {
			h.lastSCS[uint32(info.Ioa)] = info.Value
		}
		h.mu.Unlock()
		return a.SendReplyMirror(c, asdu.ActivationCon)
	case asdu.C_SE_NC_1:
		info := a.GetSetpointFloatCmd()
		h.mu.Lock()
		if info.Qos.InSelect {
			h.selected[uint32(info.Ioa)] = true
		} else {
			h.lastFloat[uint32(info.Ioa)] = info.Value
		}
		h.mu.Unlock()
		return a.SendReplyMirror(c, asdu.ActivationCon)
	case asdu.C_RC_NA_1:
		info := a.GetStepCmd()
		h.mu.Lock()
		if info.Qoc.InSelect {
			h.selected[uint32(info.Ioa)] = true
		} else {
			h.lastStep[uint32(info.Ioa)] = int(info.Value)
		}
		h.mu.Unlock()
		return a.SendReplyMirror(c, asdu.ActivationCon)
	case asdu.C_BO_NA_1:
		info := a.GetBitsString32Cmd()
		h.mu.Lock()
		h.lastBits[uint32(info.Ioa)] = info.Value
		h.mu.Unlock()
		return a.SendReplyMirror(c, asdu.ActivationCon)
	}
	return nil
}

func startTestSlave(t *testing.T, ca uint16) (addr string, handler *testSlaveHandler, stop func()) {
	t.Helper()
	handler = newTestSlaveHandler()
	_, ln, stop := listenSlave(t, "127.0.0.1:0", handler)
	return ln.Addr().String(), handler, stop
}

func newTestPoint(id, addr, group, dataType string) model.Point {
	return model.Point{ID: id, Address: addr, Group: group, DataType: dataType}
}

func TestICE104Driver_Loopback(t *testing.T) {
	addr, handler, stop := startTestSlave(t, 1)
	defer stop()

	d := NewICE104Driver().(*ICE104Driver)
	require.NoError(t, d.Init(model.DriverConfig{
		ChannelID: "ch-loopback",
		Config: map[string]any{
			"ip": "127.0.0.1", "port": portOf(addr),
			"commonAddress": 1,
			"t0":            3, "t1": 5, "t2": 2, "t3": 5,
			"generalCallInterval": 0, "clockSyncInterval": 0,
		},
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, d.Connect(ctx))
	defer func() { _ = d.Disconnect() }()
	assert.Equal(t, driver.HealthStatusGood, d.Health())

	// --- 遥测采集：总召唤 + 缓存读取 ---
	values, err := d.ReadPoints(ctx, []model.Point{
		newTestPoint("sp-1", "1", "M_SP_NA_1", "BOOL"),
		newTestPoint("ai-100", "100", "M_ME_NC_1", "FLOAT"),
		newTestPoint("ai-101", "101", "M_ME_NB_1", "INT16"),
		newTestPoint("st-102", "102", "M_ST_NA_1", "INT16"),
		newTestPoint("bo-103", "103", "M_BO_NA_1", "UINT32"),
	})
	require.NoError(t, err)
	require.Len(t, values, 5)
	assert.Equal(t, "Good", values["sp-1"].Quality)
	assert.Equal(t, true, values["sp-1"].Value)
	assert.InDelta(t, 42.5, values["ai-100"].Value, 1e-5)
	assert.EqualValues(t, -5, values["ai-101"].Value)
	assert.EqualValues(t, 7, values["st-102"].Value)
	assert.EqualValues(t, 0xDEADBEEF, values["bo-103"].Value)

	// --- 遥控（单命令 SBO） ---
	p := newTestPoint("ctl-200", "200", "C_SC_NA_1", "BOOL")
	require.NoError(t, d.WritePoint(ctx, p, true))
	handler.mu.Lock()
	require.True(t, handler.selected[200], "select step missing")
	assert.Equal(t, true, handler.lastSCS[200])
	handler.mu.Unlock()

	// --- 遥调（浮点设定值 SBO） ---
	sp := newTestPoint("ao-300", "300", "C_SE_NC_1", "FLOAT")
	require.NoError(t, d.WritePoint(ctx, sp, 12.75))
	handler.mu.Lock()
	require.True(t, handler.selected[300], "setpoint select step missing")
	assert.InDelta(t, 12.75, handler.lastFloat[300], 1e-5)
	handler.mu.Unlock()

	// --- 遥调（步调节 SBO） ---
	st := newTestPoint("rc-301", "301", "C_RC_NA_1", "INT16")
	require.NoError(t, d.WritePoint(ctx, st, 2))
	handler.mu.Lock()
	require.True(t, handler.selected[301], "step select step missing")
	assert.EqualValues(t, 2, handler.lastStep[301])
	handler.mu.Unlock()

	// --- 遥调（比特串命令，无 QOC，仅执行帧） ---
	bo := newTestPoint("bo-302", "302", "C_BO_NA_1", "UINT32")
	require.NoError(t, d.WritePoint(ctx, bo, int(0xCAFEBABE)))
	handler.mu.Lock()
	assert.EqualValues(t, 0xCAFEBABE, handler.lastBits[302])
	handler.mu.Unlock()

	// --- 控制点读回：写入成功后的回显（从站不上送 TI=45 监视数据） ---
	echoVals, err := d.ReadPoints(ctx, []model.Point{p})
	require.NoError(t, err)
	assert.Equal(t, "Good", echoVals[p.ID].Quality)
	assert.Equal(t, true, echoVals[p.ID].Value)

	// --- 连接指标 ---
	connSec, _, _, remote, _ := d.GetConnectionMetrics()
	assert.GreaterOrEqual(t, connSec, int64(0))
	assert.Contains(t, remote, addr)
}

func portOf(addr string) int {
	_, p, _ := net.SplitHostPort(addr)
	n := 0
	for _, c := range p {
		n = n*10 + int(c-'0')
	}
	return n
}
