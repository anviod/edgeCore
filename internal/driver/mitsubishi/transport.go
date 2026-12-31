package mitsubishi

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

type MCTransport struct {
	cfg driverConfig

	mu                 sync.Mutex
	conn               net.Conn
	connected          atomic.Bool
	connectTime        time.Time
	lastDisconnectTime time.Time
	reconnectCount     atomic.Int32
	localAddr          string
	remoteAddr         string

	frameCfg frameConfig

	dialFn func(network, address string, timeout time.Duration) (net.Conn, error)
}

func NewMCTransport(cfg driverConfig) *MCTransport {
	t := &MCTransport{
		cfg: cfg,
		frameCfg: frameConfig{
			networkNo: cfg.networkNo,
			pcNo:      cfg.pcNo,
			stationNo: cfg.stationNo,
		},
		remoteAddr: fmt.Sprintf("%s:%d", cfg.ip, cfg.port),
		dialFn: func(network, address string, timeout time.Duration) (net.Conn, error) {
			return net.DialTimeout(network, address, timeout)
		},
	}
	return t
}

func (t *MCTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.connected.Load() {
		return nil
	}

	addr := t.remoteAddr
	var lastErr error

	for attempt := 0; attempt <= t.cfg.maxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(attempt) * 100 * time.Millisecond
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}

		conn, err := t.dialFn("tcp", addr, t.cfg.timeout)
		if err != nil {
			lastErr = err
			zap.L().Warn("[Mitsubishi] connection failed",
				zap.Error(err),
				zap.Int("attempt", attempt),
				zap.String("addr", addr),
			)
			continue
		}

		if t.conn != nil {
			_ = t.conn.Close()
		}

		t.conn = conn
		t.connected.Store(true)
		t.connectTime = time.Now()
		t.reconnectCount.Add(1)
		t.localAddr = conn.LocalAddr().String()

		zap.L().Info("[Mitsubishi] TCP connected",
			zap.String("addr", addr),
			zap.Duration("timeout", t.cfg.timeout),
		)
		return nil
	}

	return fmt.Errorf("mitsubishi connect failed: %w", lastErr)
}

func (t *MCTransport) Disconnect() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.conn != nil {
		_ = t.conn.Close()
		t.conn = nil
	}
	if t.connected.Load() {
		t.lastDisconnectTime = time.Now()
	}
	t.connected.Store(false)
	return nil
}

func (t *MCTransport) IsConnected() bool {
	return t.connected.Load()
}

func (t *MCTransport) GetConnectionMetrics() (connectionSeconds int64, reconnectCount int64, localAddr string, remoteAddr string, lastDisconnectTime time.Time) {
	reconnectCount = int64(t.reconnectCount.Load())
	lastDisconnectTime = t.lastDisconnectTime
	remoteAddr = t.remoteAddr

	if !t.connected.Load() {
		return 0, reconnectCount, t.localAddr, remoteAddr, lastDisconnectTime
	}

	if !t.connectTime.IsZero() {
		connectionSeconds = int64(time.Since(t.connectTime).Seconds())
	}
	return connectionSeconds, reconnectCount, t.localAddr, remoteAddr, lastDisconnectTime
}

func (t *MCTransport) ReadRaw(addr *MCAddress, byteLen int, isBit bool) ([]byte, error) {
	frame := buildReadFrame(t.frameCfg, addr, byteLen, isBit)
	resp, err := t.transact(frame)
	if err != nil {
		return nil, err
	}
	_, data, err := parseResponse(resp)
	return data, err
}

func (t *MCTransport) WriteRaw(addr *MCAddress, data []byte, isBit bool) error {
	frame := buildWriteFrame(t.frameCfg, addr, data, isBit)
	resp, err := t.transact(frame)
	if err != nil {
		return err
	}
	_, _, err = parseResponse(resp)
	return err
}

func (t *MCTransport) transact(frame []byte) ([]byte, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()

	if !t.connected.Load() || conn == nil {
		return nil, fmt.Errorf("mitsubishi not connected")
	}

	_ = conn.SetDeadline(time.Now().Add(t.cfg.timeout))

	if _, err := conn.Write(frame); err != nil {
		t.markDisconnected()
		return nil, fmt.Errorf("mitsubishi write failed: %w", err)
	}

	resp, err := readFrame(conn)
	if err != nil {
		// 帧未读完整就断开连接，避免残留字节错位到下一次请求。
		t.markDisconnected()
		return nil, fmt.Errorf("mitsubishi read failed: %w", err)
	}
	return resp, nil
}

// readFrame 按 3E 帧头中的数据长度（字节 7-8，自结束代码起算）读取一个完整响应。
func readFrame(r io.Reader) ([]byte, error) {
	header := make([]byte, 9)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	resp := make([]byte, len(header)+int(binary.LittleEndian.Uint16(header[7:9])))
	copy(resp, header)
	if _, err := io.ReadFull(r, resp[len(header):]); err != nil {
		return nil, err
	}
	return resp, nil
}

func (t *MCTransport) markDisconnected() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.conn != nil {
		_ = t.conn.Close()
		t.conn = nil
	}
	if t.connected.Load() {
		t.lastDisconnectTime = time.Now()
	}
	t.connected.Store(false)
}
