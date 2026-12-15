//go:build integration

package ice104

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/anviod/edgeCore/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// liveSimulatorAddr is the local IEC 104 slave simulator:
// 192.168.3.200:2404, common address 101. Skipped when unreachable.
const liveSimulatorAddr = "192.168.3.200:2404"
const liveSimulatorCA = 101

// TestIntegrationWithLiveSimulator performs an end-to-end check against the
// real slave simulator: STARTDT, general interrogation, telemetry reads from
// the shadow cache and a select-before-operate single command.
func TestIntegrationWithLiveSimulator(t *testing.T) {
	if !reachable(liveSimulatorAddr) {
		t.Skipf("live simulator %s unreachable, skipping", liveSimulatorAddr)
	}

	d := NewICE104Driver().(*ICE104Driver)
	require.NoError(t, d.Init(model.DriverConfig{
		ChannelID: "ch-live-sim",
		Config: map[string]any{
			"ip": "192.168.3.200", "port": 2404,
			"commonAddress": liveSimulatorCA,
			"t0":            5, "t1": 15, "t2": 10, "t3": 20,
			"generalCallInterval": 0, "clockSyncInterval": 0,
		},
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	require.NoError(t, d.Connect(ctx))
	defer func() { _ = d.Disconnect() }()

	// --- 总召唤 ---
	require.NoError(t, d.transport.GeneralInterrogate(ctx))

	d.transport.cacheMu.RLock()
	cached := len(d.transport.cache)
	d.transport.cacheMu.RUnlock()
	t.Logf("shadow cache entries after GI: %d", cached)
	assert.Greater(t, cached, 100, "GI should populate a large shadow cache")

	// --- 遥测: 用缓存中实际存在的 TI:IOA 反查 ReadPoints ---
	d.transport.cacheMu.RLock()
	var sampleKey string
	for k := range d.transport.cache {
		sampleKey = k
		break
	}
	d.transport.cacheMu.RUnlock()
	require.NotEmpty(t, sampleKey)

	// sampleKey = "<TI>:<IOA>"; rebuild a point for it.
	var ti, ioa int
	_, _ = fmt.Sscanf(sampleKey, "%d:%d", &ti, &ioa)
	group := monitorGroupName(ti)
	values, err := d.ReadPoints(ctx, []model.Point{
		{ID: "live-1", Address: strconv.Itoa(ioa), Group: group, DataType: "FLOAT"},
	})
	require.NoError(t, err)
	require.Len(t, values, 1)
	assert.Equal(t, "Good", values["live-1"].Quality)
	t.Logf("live sample TI=%d IOA=%d group=%s value=%v", ti, ioa, group, values["live-1"].Value)

	// --- 遥控: C_SC_NA_1 SBO 到控制点 24577 (模拟器已配置该控制点) ---
	ctl := model.Point{ID: "ctl-live", Address: "24577", Group: "C_SC_NA_1", DataType: "BOOL"}
	err = d.WritePoint(ctx, ctl, true)
	assert.NoError(t, err, "select-before-operate single command should be confirmed")
}

func reachable(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func monitorGroupName(ti int) string {
	switch ti {
	case 1:
		return "M_SP_NA_1"
	case 3:
		return "M_DP_NA_1"
	case 9:
		return "M_ME_NA_1"
	case 11:
		return "M_ME_NB_1"
	case 13:
		return "M_ME_NC_1"
	default:
		return "M_ME_NC_1"
	}
}
