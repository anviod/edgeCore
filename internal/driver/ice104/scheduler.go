package ice104

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/anviod/edgeCore/internal/model"
	"go.uber.org/zap"
)

// ICE104Scheduler implements the point level ReadPoints / WritePoint flows
// on top of the transport (general interrogation + shadow cache reads).
type ICE104Scheduler struct {
	transport *ICE104Transport
	decoder   *ICE104Decoder
	cfg       deviceConfig
}

func NewICE104Scheduler(transport *ICE104Transport, decoder *ICE104Decoder, cfg map[string]any) *ICE104Scheduler {
	return &ICE104Scheduler{
		transport: transport,
		decoder:   decoder,
		cfg:       parseDeviceConfig(cfg),
	}
}

// isWriteOnlyPoint reports whether the point is a control/output point that
// the controlled station never reports as monitor data.
func isWriteOnlyPoint(p model.Point) bool {
	if strings.EqualFold(strings.TrimSpace(p.ReadWrite), "write") {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(p.Group), "C_")
}

func (s *ICE104Scheduler) ReadPoints(ctx context.Context, points []model.Point) (map[string]model.Value, error) {
	if s.transport == nil || !s.transport.IsConnected() {
		// Hot path must not dial inline; the reconnect is single-flight and
		// the next scan cycle picks up the recovered session.
		if s.transport != nil {
			s.transport.ScheduleReconnect()
		}
		return nil, fmt.Errorf("ice104 not connected")
	}
	if len(points) == 0 {
		return map[string]model.Value{}, nil
	}

	needsGeneralCall := false
	for _, p := range points {
		if p.ReportMode == "event" || p.ReadWrite == "Subscribe" || isWriteOnlyPoint(p) {
			continue
		}
		needsGeneralCall = true
		break
	}

	if needsGeneralCall {
		callCtx, cancel := context.WithTimeout(ctx, s.transport.currentCfg().T1)
		err := s.transport.GeneralInterrogate(callCtx)
		cancel()
		if err != nil {
			return nil, err
		}
	}

	out := make(map[string]model.Value, len(points))
	deadline := time.Now().Add(s.transport.currentCfg().T1)

	for _, p := range points {
		typeID, ioa, err := s.decoder.PointMeta(p)
		if err != nil {
			out[p.ID] = model.Value{PointID: p.ID, Quality: "Bad", TS: time.Now()}
			continue
		}

		// Write-only control points (C_* groups / readwrite=write) are never
		// reported by the controlled station as monitor data. Serve the echo
		// of the last confirmed command so scan cycles don't count them as
		// failures and degrade the device.
		if isWriteOnlyPoint(p) {
			ctlTI := s.decoder.resolveControlTypeID(p.Group, nil)
			if echo, ok := s.transport.GetWriteEcho(ctlTI, ioa); ok {
				out[p.ID] = s.decoder.ToModelValue(p, echo)
			} else {
				out[p.ID] = model.Value{PointID: p.ID, Quality: "Good", Value: nil, TS: time.Now()}
			}
			continue
		}

		key := s.decoder.PointKey(typeID, ioa)

		var cp cachedPoint
		var ok bool
		for time.Now().Before(deadline) {
			cp, ok = s.transport.GetCached(key)
			if ok {
				break
			}
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		if !ok {
			out[p.ID] = model.Value{PointID: p.ID, Quality: "Bad", TS: time.Now()}
			continue
		}
		out[p.ID] = s.decoder.ToModelValue(p, cp)
	}
	return out, nil
}

func (s *ICE104Scheduler) WritePoint(ctx context.Context, point model.Point, value any) error {
	if s.transport == nil || !s.transport.IsConnected() {
		if s.transport != nil {
			s.transport.ScheduleReconnect()
		}
		return fmt.Errorf("ice104 not connected")
	}
	ioa, err := s.decoder.ParseAddress(point.Address)
	if err != nil {
		return err
	}

	ti := s.decoder.resolveControlTypeID(point.Group, value)
	normalized, ok := normalizeControlValue(ti, value)
	if !ok {
		return fmt.Errorf("ice104 cannot encode %v (type %T) as TI=%d", value, value, ti)
	}
	if err := s.transport.WriteControl(ctx, ti, ioa, normalized); err != nil {
		zap.L().Warn("[ICE104] write point failed",
			zap.String("point", point.ID), zap.Uint32("ioa", ioa), zap.Error(err))
		return err
	}
	return nil
}
