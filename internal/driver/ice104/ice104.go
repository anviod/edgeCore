package ice104

import (
	"context"
	"fmt"
	"time"

	"github.com/anviod/edgeCore/internal/driver"
	"github.com/anviod/edgeCore/internal/model"

	"go.uber.org/zap"
)

func init() {
	driver.RegisterDriver("iec60870-5-104", func() driver.Driver {
		return NewICE104Driver()
	})
}

// ICE104Driver is the edgeCore driver for IEC 60870-5-104 controlled
// stations. The protocol stack lives in the public library
// github.com/anviod/IEC-60870-5-104 (asdu/protocol/master packages).
type ICE104Driver struct {
	config    model.DriverConfig
	transport *ICE104Transport
	decoder   *ICE104Decoder
	scheduler *ICE104Scheduler
}

func NewICE104Driver() driver.Driver {
	return &ICE104Driver{}
}

func (d *ICE104Driver) Init(cfg model.DriverConfig) error {
	d.config = cfg
	d.decoder = NewICE104Decoder()
	d.transport = NewICE104Transport(cfg.Config)
	d.scheduler = NewICE104Scheduler(d.transport, d.decoder, cfg.Config)
	zap.L().Info("[ICE104] driver initialized", zap.Any("config", cfg.Config))
	return nil
}

func (d *ICE104Driver) Connect(ctx context.Context) error {
	if d.transport == nil {
		return fmt.Errorf("ice104 driver not initialized")
	}
	if err := d.transport.Connect(ctx); err != nil {
		return fmt.Errorf("ice104 connection failed: %w", err)
	}
	return nil
}

func (d *ICE104Driver) Disconnect() error {
	if d.transport != nil {
		return d.transport.Disconnect()
	}
	return nil
}

func (d *ICE104Driver) Health() driver.HealthStatus {
	if d.transport == nil || !d.transport.IsConnected() {
		return driver.HealthStatusBad
	}
	return driver.HealthStatusGood
}

func (d *ICE104Driver) SetSlaveID(_ uint8) error {
	return nil
}

// ScheduleReconnect implements drv.ReconnectScheduler: the channel watchdog
// calls it when Health() reports Bad, asking the transport to reconnect.
func (d *ICE104Driver) ScheduleReconnect(ctx context.Context, timeout time.Duration) {
	if d.transport != nil {
		d.transport.ScheduleReconnect()
	}
}

func (d *ICE104Driver) SetDeviceConfig(config map[string]any) error {
	if d.transport == nil {
		return nil
	}
	// Device-level config overrides channel-level keys only. edgeCore passes
	// the (usually sparse) device config here — replacing the whole config
	// would reset channel settings such as commonAddress to defaults.
	merged := make(map[string]any, len(d.config.Config)+len(config))
	for k, v := range d.config.Config {
		merged[k] = v
	}
	for k, v := range config {
		merged[k] = v
	}
	d.transport.UpdateConfig(parseDeviceConfig(merged))
	if d.scheduler != nil {
		d.scheduler.cfg = parseDeviceConfig(merged)
	}
	return nil
}

func (d *ICE104Driver) GetConnectionMetrics() (connectionSeconds int64, reconnectCount int64, localAddr string, remoteAddr string, lastDisconnectTime time.Time) {
	if d.transport == nil {
		if d.config.Config != nil {
			return 0, 0, "", parseDeviceConfig(d.config.Config).remoteAddr(), time.Time{}
		}
		return
	}
	connectionSeconds, reconnectCount, localAddr, remoteAddr, lastDisconnectTime = d.transport.GetConnectionMetrics()
	if remoteAddr == "" && d.config.Config != nil {
		remoteAddr = parseDeviceConfig(d.config.Config).remoteAddr()
	}
	return
}

func (d *ICE104Driver) ReadPoints(ctx context.Context, points []model.Point) (map[string]model.Value, error) {
	if d.scheduler == nil {
		return nil, fmt.Errorf("ice104 driver not initialized")
	}
	return d.scheduler.ReadPoints(ctx, points)
}

func (d *ICE104Driver) WritePoint(ctx context.Context, point model.Point, value any) error {
	if d.scheduler == nil {
		return fmt.Errorf("ice104 driver not initialized")
	}
	return d.scheduler.WritePoint(ctx, point, value)
}
