package ice104

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anviod/IEC-60870-5-104/asdu"
	libmaster "github.com/anviod/IEC-60870-5-104/master"
	"github.com/anviod/IEC-60870-5-104/protocol"
	"go.uber.org/zap"
)

// commandEvent is one control-direction confirmation (COT=ActCon) received
// from the controlled station.
type commandEvent struct {
	typeID   asdu.TypeID
	ioa      uint32
	negative bool
}

// ICE104Transport owns the IEC 104 master session, the shadow value cache
// and the control-command flows. The protocol stack (APCI k/w, t0..t3,
// TESTFR, STARTDT, auto reconnect) is provided by the public
// github.com/anviod/IEC-60870-5-104/master package.
type ICE104Transport struct {
	cfg deviceConfig

	mu         sync.Mutex
	master     *libmaster.Master
	connecting atomic.Bool

	// sessionCtx owns the master lifetime. It must NOT be the caller's
	// connect context: edgeCore cancels that one right after Connect
	// returns, which would tear down an established session.
	sessionCtx    context.Context
	sessionCancel context.CancelFunc

	// reconnectMu serialises self-healing reconnects (single flight).
	reconnectMu sync.Mutex

	connectTime        time.Time
	lastDisconnectTime time.Time
	reconnectCount     atomic.Int64
	localAddr          string

	cacheMu sync.RWMutex
	cache   map[string]cachedPoint

	// writeEcho remembers the last successfully issued control command per
	// control point key ("TI:IOA"). Write-only points are never reported by
	// the controlled station as monitor data, so reads serve the echo.
	writeEchoMu sync.RWMutex
	writeEcho   map[string]cachedPoint

	// general interrogation synchronisation, guarded by giMu
	giMu     sync.Mutex
	giConCh  chan struct{}
	giTermCh chan struct{}

	cmdCh chan commandEvent

	decoder *ICE104Decoder

	// periodic tasks
	stopCh   chan struct{}
	stopOnce sync.Once
}

func NewICE104Transport(cfg map[string]any) *ICE104Transport {
	return &ICE104Transport{
		cfg:       parseDeviceConfig(cfg),
		cache:     make(map[string]cachedPoint),
		writeEcho: make(map[string]cachedPoint),
		cmdCh:     make(chan commandEvent, 64),
		decoder:   NewICE104Decoder(),
		stopCh:    make(chan struct{}),
	}
}

// asduHandler implements the library master.Handler interface, routing
// monitoring ASDUs into the cache and confirmations into waiters.
type asduHandler struct {
	t *ICE104Transport
}

var _ libmaster.Handler = asduHandler{}

func (h asduHandler) InterrogationHandler(_ asdu.Connect, a *asdu.ASDU) error {
	// The master routes every C_IC_NA_1 here: both the ActCon and the
	// ActTerm reply of a general interrogation.
	switch a.Coa.Cause {
	case asdu.ActivationCon:
		h.t.signalGI(h.t.giConCh)
	case asdu.ActivationTerm:
		h.t.signalGI(h.t.giConCh)
		h.t.signalGI(h.t.giTermCh)
	}
	return nil
}

func (h asduHandler) CounterInterrogationHandler(_ asdu.Connect, a *asdu.ASDU) error {
	if a.Coa.Cause == asdu.ActivationTerm {
		h.t.signalGI(h.t.giTermCh)
	}
	return nil
}

func (h asduHandler) ReadHandler(_ asdu.Connect, a *asdu.ASDU) error {
	h.t.storeMonitoring(a)
	return nil
}

func (h asduHandler) TestCommandHandler(_ asdu.Connect, _ *asdu.ASDU) error      { return nil }
func (h asduHandler) ClockSyncHandler(_ asdu.Connect, _ *asdu.ASDU) error        { return nil }
func (h asduHandler) ResetProcessHandler(_ asdu.Connect, _ *asdu.ASDU) error     { return nil }
func (h asduHandler) DelayAcquisitionHandler(_ asdu.Connect, _ *asdu.ASDU) error { return nil }

func (h asduHandler) ASDUHandler(_ asdu.Connect, a *asdu.ASDU) error {
	// Control-direction confirmations (COT=ActCon / ActDecon).
	if isControlTypeID(a.Type) {
		if a.Coa.Cause == asdu.ActivationCon {
			ev := commandEvent{typeID: a.Type, negative: a.Coa.IsNegative}
			switch a.Type {
			case asdu.C_SC_NA_1:
				info := a.GetSingleCmd()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_DC_NA_1:
				info := a.GetDoubleCmd()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_SE_NA_1:
				info := a.GetSetpointNormalCmd()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_SE_NB_1:
				info := a.GetSetpointCmdScaled()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_SE_NC_1:
				info := a.GetSetpointFloatCmd()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_RC_NA_1:
				info := a.GetStepCmd()
				ev.ioa = uint32(info.Ioa)
			case asdu.C_BO_NA_1:
				info := a.GetBitsString32Cmd()
				ev.ioa = uint32(info.Ioa)
			default:
				return nil
			}
			select {
			case h.t.cmdCh <- ev:
			default:
			}
		}
		return nil
	}
	h.t.storeMonitoring(a)
	return nil
}

func isControlTypeID(ti asdu.TypeID) bool {
	switch ti {
	case asdu.C_SC_NA_1, asdu.C_DC_NA_1, asdu.C_RC_NA_1, asdu.C_BO_NA_1,
		asdu.C_SE_NA_1, asdu.C_SE_NB_1, asdu.C_SE_NC_1:
		return true
	}
	return false
}

func (t *ICE104Transport) signalGI(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// storeMonitoring decodes a monitoring ASDU and updates the shadow cache.
func (t *ICE104Transport) storeMonitoring(a *asdu.ASDU) {
	points := t.decoder.decodeASDU(a)
	if len(points) == 0 {
		return
	}
	t.cacheMu.Lock()
	for _, p := range points {
		if p.TS.IsZero() {
			p.TS = time.Now()
		}
		t.cache[t.decoder.PointKey(p.TypeID, p.IOA)] = p
	}
	t.cacheMu.Unlock()
}

// GetCached returns a cached point by cache key.
func (t *ICE104Transport) GetCached(key string) (cachedPoint, bool) {
	t.cacheMu.RLock()
	defer t.cacheMu.RUnlock()
	cp, ok := t.cache[key]
	return cp, ok
}

// Connect establishes the TCP session and waits for STARTDT confirmation.
// The library master keeps reconnecting in the background afterwards.
func (t *ICE104Transport) Connect(ctx context.Context) error {
	if t.IsConnected() {
		return nil
	}
	cfg := t.currentCfg()
	// Serialise concurrent Connect calls (channel start and device
	// registration can race): the loser must not tear down the winner's
	// freshly dialled master.
	if !t.connecting.CompareAndSwap(false, true) {
		return nil
	}
	defer t.connecting.Store(false)

	t.mu.Lock()
	// Close a stale session first (e.g. after a previous failed Connect).
	if t.master != nil {
		_ = t.master.Close()
		t.master = nil
	}
	if t.sessionCancel != nil {
		t.sessionCancel()
	}
	t.sessionCtx, t.sessionCancel = nil, nil
	t.mu.Unlock()

	opt := libmaster.NewOption()
	if err := opt.AddRemoteServer(cfg.remoteAddr()); err != nil {
		return fmt.Errorf("ice104 remote server %q: %w", cfg.remoteAddr(), err)
	}
	opt.SetConfig(protocol.Config{
		ConnectTimeout0:   cfg.T0,
		SendUnAckLimitK:   uint16(cfg.K),
		SendUnAckTimeout1: cfg.T1,
		RecvUnAckLimitW:   uint16(cfg.W),
		RecvUnAckTimeout2: cfg.T2,
		IdleTimeout3:      cfg.T3,
	})
	opt.SetReconnectInterval(cfg.RetryInterval)

	handler := asduHandler{t: t}
	m := libmaster.NewMaster(handler, opt)
	m.LogMode(false)
	m.SetOnConnectHandler(func(c *libmaster.Master) {
		if conn := c.UnderlyingConn(); conn != nil {
			t.mu.Lock()
			t.localAddr = conn.LocalAddr().String()
			if t.connectTime.IsZero() {
				t.connectTime = time.Now()
			} else {
				t.reconnectCount.Add(1)
			}
			t.mu.Unlock()
		}
		c.SendStartDt()
	})
	m.SetConnectionLostHandler(func(*libmaster.Master) {
		t.mu.Lock()
		t.lastDisconnectTime = time.Now()
		t.mu.Unlock()
	})
	m.StartContext(t.sessionContext())
	t.mu.Lock()
	t.master = m
	t.mu.Unlock()
	t.startPeriodicTasks()

	// STARTDT confirmation is our "connected" criterion. The caller ctx
	// bounds only this wait — the session itself lives on sessionContext.
	deadline := time.Now().Add(cfg.T0)
	for {
		if m.IsActive() {
			return nil
		}
		select {
		case <-ctx.Done():
			_ = m.Close()
			t.mu.Lock()
			t.master = nil
			if t.sessionCancel != nil {
				t.sessionCancel()
			}
			t.sessionCtx, t.sessionCancel = nil, nil
			t.mu.Unlock()
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			_ = m.Close()
			t.mu.Lock()
			t.master = nil
			if t.sessionCancel != nil {
				t.sessionCancel()
			}
			t.sessionCtx, t.sessionCancel = nil, nil
			t.mu.Unlock()
			return fmt.Errorf("ice104 STARTDT confirmation timeout (%s) to %s",
				cfg.T0, cfg.remoteAddr())
		}
	}
}

// sessionContext returns (lazily creating) the background context that owns
// the master session lifetime.
func (t *ICE104Transport) sessionContext() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sessionCtx == nil {
		t.sessionCtx, t.sessionCancel = context.WithCancel(context.Background())
	}
	return t.sessionCtx
}

// Disconnect stops the session and the periodic tasks.
func (t *ICE104Transport) Disconnect() error {
	t.stopOnce.Do(func() {
		close(t.stopCh)
	})
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sessionCancel != nil {
		t.sessionCancel()
	}
	if t.master != nil {
		err := t.master.Close()
		t.master = nil
		return err
	}
	return nil
}

// IsConnected reports whether STARTDT is confirmed right now.
func (t *ICE104Transport) IsConnected() bool {
	t.mu.Lock()
	m := t.master
	t.mu.Unlock()
	return m != nil && m.IsActive()
}

// GetConnectionMetrics reports transport-level connection metrics.
func (t *ICE104Transport) GetConnectionMetrics() (connectionSeconds int64, reconnectCount int64, localAddr string, remoteAddr string, lastDisconnectTime time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cfg := t.cfg
	if !t.connectTime.IsZero() {
		connectionSeconds = int64(time.Since(t.connectTime).Seconds())
	}
	return connectionSeconds, t.reconnectCount.Load(), t.localAddr, cfg.remoteAddr(), t.lastDisconnectTime
}

// startPeriodicTasks launches the background general interrogation and
// clock synchronisation loops; both stop when stopCh is closed.
func (t *ICE104Transport) startPeriodicTasks() {
	cfg := t.currentCfg()
	if cfg.GeneralCallInterval > 0 {
		go func(interval time.Duration) {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-t.stopCh:
					return
				case <-ticker.C:
					ctx, cancel := context.WithTimeout(context.Background(), cfg.T1)
					_ = t.GeneralInterrogate(ctx)
					cancel()
				}
			}
		}(cfg.GeneralCallInterval)
	}
	if cfg.ClockSyncInterval > 0 {
		go func(interval time.Duration) {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-t.stopCh:
					return
				case <-ticker.C:
					t.mu.Lock()
					m := t.master
					t.mu.Unlock()
					if m != nil && m.IsActive() {
						err := m.ClockSynchronizationCmd(
							asdu.CauseOfTransmission{Cause: asdu.Activation},
							asdu.CommonAddr(cfg.CommonAddress), time.Now())
						if err != nil {
							zap.L().Debug("[ICE104] clock sync failed", zap.Error(err))
						}
					}
				}
			}
		}(cfg.ClockSyncInterval)
	}
}

// GeneralInterrogate performs C_IC_NA_1 and waits for the activation-term
// confirmation. A timeout is logged but not returned as an error so the
// caller can still use whatever has already arrived in the cache.
func (t *ICE104Transport) GeneralInterrogate(ctx context.Context) error {
	t.mu.Lock()
	m := t.master
	t.mu.Unlock()
	if m == nil || !m.IsActive() {
		return fmt.Errorf("ice104 not connected")
	}
	cfg := t.currentCfg()

	t.giMu.Lock()
	defer t.giMu.Unlock()
	t.giConCh = make(chan struct{}, 1)
	t.giTermCh = make(chan struct{}, 1)

	if err := m.InterrogationCmd(
		asdu.CauseOfTransmission{Cause: asdu.Activation},
		asdu.CommonAddr(cfg.CommonAddress), asdu.QOIStation); err != nil {
		return fmt.Errorf("ice104 general interrogation send: %w", err)
	}

	select {
	case <-t.giTermCh:
		return nil
	case <-ctx.Done():
		zap.L().Debug("[ICE104] general interrogation timed out", zap.Error(ctx.Err()))
		return nil
	}
}

// waitCommandCon waits for the activation confirmation of a control command.
func (t *ICE104Transport) waitCommandCon(ctx context.Context, ti asdu.TypeID, ioa uint32) error {
	deadline := time.NewTimer(t.currentCfg().T1)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("ice104 control confirmation timeout TI=%d IOA=%d", ti, ioa)
		case ev := <-t.cmdCh:
			if ev.typeID != ti || ev.ioa != ioa {
				continue
			}
			if ev.negative {
				return fmt.Errorf("ice104 control rejected TI=%d IOA=%d", ti, ioa)
			}
			return nil
		}
	}
}

// sendControl sends one control step (select or execute) for the given TI.
func (t *ICE104Transport) sendControl(ctx context.Context, ti asdu.TypeID, ioa uint32, value any, isSelect bool) error {
	t.mu.Lock()
	m := t.master
	t.mu.Unlock()
	if m == nil || !m.IsActive() {
		return fmt.Errorf("ice104 not connected")
	}
	ca := asdu.CommonAddr(t.currentCfg().CommonAddress)
	coa := asdu.CauseOfTransmission{Cause: asdu.Activation}

	var err error
	switch ti {
	case asdu.C_SC_NA_1:
		state, _ := value.(bool)
		err = asdu.SingleCmd(m, ti, coa, ca, asdu.SingleCommandInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: state,
			Qoc: asdu.QualifierOfCommand{InSelect: isSelect},
		})
	case asdu.C_DC_NA_1:
		cmd, _ := value.(asdu.DoubleCommand)
		err = asdu.DoubleCmd(m, ti, coa, ca, asdu.DoubleCommandInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: cmd,
			Qoc: asdu.QualifierOfCommand{InSelect: isSelect},
		})
	case asdu.C_SE_NA_1:
		n, _ := value.(asdu.Normalize)
		err = asdu.SetpointCmdNormal(m, ti, coa, ca, asdu.SetpointCommandNormalInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: n,
			Qos: asdu.QualifierOfSetpointCmd{InSelect: isSelect},
		})
	case asdu.C_SE_NB_1:
		s, _ := value.(int16)
		err = asdu.SetpointCmdScaled(m, ti, coa, ca, asdu.SetpointCommandScaledInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: s,
			Qos: asdu.QualifierOfSetpointCmd{InSelect: isSelect},
		})
	case asdu.C_SE_NC_1:
		f, _ := value.(float32)
		err = asdu.SetpointCmdFloat(m, ti, coa, ca, asdu.SetpointCommandFloatInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: f,
			Qos: asdu.QualifierOfSetpointCmd{InSelect: isSelect},
		})
	case asdu.C_RC_NA_1:
		cmd, _ := value.(asdu.StepCommand)
		err = asdu.StepCmd(m, ti, coa, ca, asdu.StepCommandInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: cmd,
			Qoc: asdu.QualifierOfCommand{InSelect: isSelect},
		})
	case asdu.C_BO_NA_1:
		bits, _ := value.(uint32)
		// Note: the library's BitsString32CommandInfo carries no QOC, so
		// select/execute frames are identical for C_BO; stations that
		// require SBO with qualifier will reject the select step.
		err = asdu.BitsString32Cmd(m, ti, coa, ca, asdu.BitsString32CommandInfo{
			Ioa: asdu.InfoObjAddr(ioa), Value: bits,
		})
	default:
		return fmt.Errorf("ice104 unsupported control TI=%d", ti)
	}
	if err != nil {
		_ = ctx
		return fmt.Errorf("ice104 control send TI=%d IOA=%d: %w", ti, ioa, err)
	}
	return nil
}

// WriteControl performs the full select-before-operate flow:
// select (ACT) → ActCon → execute (ACT) → ActCon.
func (t *ICE104Transport) WriteControl(ctx context.Context, ti asdu.TypeID, ioa uint32, value any) error {
	selectCtx, cancel := context.WithTimeout(ctx, t.currentCfg().T1)
	defer cancel()
	if err := t.sendControl(selectCtx, ti, ioa, value, true); err != nil {
		return err
	}
	if err := t.waitCommandCon(selectCtx, ti, ioa); err != nil {
		return fmt.Errorf("ice104 select failed IOA=%d: %w", ioa, err)
	}

	execCtx, cancel2 := context.WithTimeout(ctx, t.currentCfg().T1)
	defer cancel2()
	if err := t.sendControl(execCtx, ti, ioa, value, false); err != nil {
		return err
	}
	if err := t.waitCommandCon(execCtx, ti, ioa); err != nil {
		return fmt.Errorf("ice104 execute failed IOA=%d: %w", ioa, err)
	}
	t.recordWriteEcho(ti, ioa, value)
	return nil
}

// recordWriteEcho stores the confirmed command value for write-only point
// reads.
func (t *ICE104Transport) recordWriteEcho(ti asdu.TypeID, ioa uint32, value any) {
	var v any
	switch ti {
	case asdu.C_SC_NA_1:
		v, _ = value.(bool)
	case asdu.C_DC_NA_1:
		if cmd, ok := value.(asdu.DoubleCommand); ok {
			v = int(cmd)
		}
	case asdu.C_SE_NA_1:
		if n, ok := value.(asdu.Normalize); ok {
			v = float64(n) / 32768.0
		}
	case asdu.C_SE_NB_1:
		v, _ = value.(int16)
	case asdu.C_SE_NC_1:
		if f, ok := value.(float32); ok {
			v = float64(f)
		}
	case asdu.C_RC_NA_1:
		if cmd, ok := value.(asdu.StepCommand); ok {
			v = int(cmd)
		}
	case asdu.C_BO_NA_1:
		if bits, ok := value.(uint32); ok {
			v = bits
		}
	default:
		return
	}
	t.writeEchoMu.Lock()
	t.writeEcho[t.decoder.PointKey(ti, ioa)] = cachedPoint{
		TypeID: ti, IOA: ioa, Value: v, Quality: "Good", TS: time.Now(),
	}
	t.writeEchoMu.Unlock()
}

// GetWriteEcho returns the echo of the last confirmed control command.
func (t *ICE104Transport) GetWriteEcho(ti asdu.TypeID, ioa uint32) (cachedPoint, bool) {
	t.writeEchoMu.RLock()
	defer t.writeEchoMu.RUnlock()
	cp, ok := t.writeEcho[t.decoder.PointKey(ti, ioa)]
	return cp, ok
}

// localAddrString returns the current local TCP address, if connected.
func (t *ICE104Transport) localAddrString() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.master != nil {
		if conn := t.master.UnderlyingConn(); conn != nil {
			if addr := conn.LocalAddr(); addr != nil {
				if tcp, ok := addr.(*net.TCPAddr); ok {
					return tcp.IP.String()
				}
			}
		}
	}
	return ""
}

// UpdateConfig atomically replaces the device config (used by SetDeviceConfig
// merges). Concurrent readers snapshot it via currentCfg().
func (t *ICE104Transport) UpdateConfig(cfg deviceConfig) {
	t.mu.Lock()
	changed := cfg != t.cfg
	t.mu.Unlock()
	if !changed {
		return
	}
	t.mu.Lock()
	t.cfg = cfg
	t.mu.Unlock()
}

// currentCfg returns a snapshot of the device config.
func (t *ICE104Transport) currentCfg() deviceConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// ScheduleReconnect triggers a single-flight reconnect when the session is
// down. It never blocks the caller; the attempt runs in the background.
func (t *ICE104Transport) ScheduleReconnect() {
	if t.IsConnected() {
		return
	}
	if !t.reconnectMu.TryLock() {
		return // an attempt is already in flight
	}
	go func() {
		defer t.reconnectMu.Unlock()
		if t.IsConnected() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), t.currentCfg().T0)
		defer cancel()
		if err := t.Connect(ctx); err != nil {
			zap.L().Warn("[ICE104] reconnect failed",
				zap.String("remote", t.currentCfg().remoteAddr()), zap.Error(err))
		}
	}()
}
