package ice104

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/anviod/IEC-60870-5-104/asdu"
	"github.com/anviod/edgeCore/internal/model"
)

// cachedPoint is one decoded monitoring value held in the shadow cache.
// TypeID is the *base* (non-time-tagged) monitor type so that points whose
// Group is e.g. "M_ME_NC_1" still match frames the slave sends as
// M_ME_TF_1 (float + CP56 time tag).
type cachedPoint struct {
	TypeID  asdu.TypeID
	IOA     uint32
	Value   any
	Quality string
	TS      time.Time
}

// ICE104Decoder maps model.Point definitions to IEC 104 types and turns
// received ASDUs into cachedPoint values.
type ICE104Decoder struct{}

func NewICE104Decoder() *ICE104Decoder {
	return &ICE104Decoder{}
}

var monitorTypeIDByName = map[string]asdu.TypeID{
	"M_SP_NA_1": asdu.M_SP_NA_1,
	"M_SP_TA_1": asdu.M_SP_NA_1,
	"M_SP_TB_1": asdu.M_SP_NA_1,
	"M_DP_NA_1": asdu.M_DP_NA_1,
	"M_DP_TA_1": asdu.M_DP_NA_1,
	"M_DP_TB_1": asdu.M_DP_NA_1,
	"M_ME_NA_1": asdu.M_ME_NA_1,
	"M_ME_TA_1": asdu.M_ME_NA_1,
	"M_ME_TD_1": asdu.M_ME_NA_1,
	"M_ME_ND_1": asdu.M_ME_NA_1,
	"M_ME_NB_1": asdu.M_ME_NB_1,
	"M_ME_TB_1": asdu.M_ME_NB_1,
	"M_ME_TE_1": asdu.M_ME_NB_1,
	"M_ME_NC_1": asdu.M_ME_NC_1,
	"M_ME_TC_1": asdu.M_ME_NC_1,
	"M_ME_TF_1": asdu.M_ME_NC_1,
	"M_IT_NA_1": asdu.M_IT_NA_1,
	"M_IT_TA_1": asdu.M_IT_NA_1,
	"M_IT_TB_1": asdu.M_IT_NA_1,
	"M_ST_NA_1": asdu.M_ST_NA_1,
	"M_ST_TA_1": asdu.M_ST_NA_1,
	"M_ST_TB_1": asdu.M_ST_NA_1,
	"M_BO_NA_1": asdu.M_BO_NA_1,
	"M_BO_TA_1": asdu.M_BO_NA_1,
	"M_BO_TB_1": asdu.M_BO_NA_1,
}

var controlTypeIDByName = map[string]asdu.TypeID{
	"C_SC_NA_1": asdu.C_SC_NA_1,
	"C_SC_TA_1": asdu.C_SC_NA_1,
	"C_DC_NA_1": asdu.C_DC_NA_1,
	"C_DC_TA_1": asdu.C_DC_NA_1,
	"C_SE_NA_1": asdu.C_SE_NA_1,
	"C_SE_TA_1": asdu.C_SE_NA_1,
	"C_SE_NB_1": asdu.C_SE_NB_1,
	"C_SE_TB_1": asdu.C_SE_NB_1,
	"C_SE_NC_1": asdu.C_SE_NC_1,
	"C_SE_TC_1": asdu.C_SE_NC_1,
	"C_RC_NA_1": asdu.C_RC_NA_1,
	"C_RC_TA_1": asdu.C_RC_NA_1,
	"C_BO_NA_1": asdu.C_BO_NA_1,
	"C_BO_TA_1": asdu.C_BO_NA_1,
}

// resolveMonitorTypeID returns the base monitor TI for a point definition.
func (d *ICE104Decoder) resolveMonitorTypeID(group, dataType string) asdu.TypeID {
	if id, ok := monitorTypeIDByName[strings.TrimSpace(group)]; ok {
		return id
	}
	switch strings.ToUpper(strings.TrimSpace(dataType)) {
	case "BOOL", "BIT":
		return asdu.M_SP_NA_1
	case "INT16", "UINT16":
		return asdu.M_ME_NB_1
	case "INT32", "UINT32":
		return asdu.M_IT_NA_1
	default:
		return asdu.M_ME_NC_1
	}
}

// resolveControlTypeID returns the control TI used to write a point.
func (d *ICE104Decoder) resolveControlTypeID(group string, value any) asdu.TypeID {
	if id, ok := controlTypeIDByName[strings.TrimSpace(group)]; ok {
		return id
	}
	switch value.(type) {
	case bool:
		return asdu.C_SC_NA_1
	default:
		return asdu.C_SE_NC_1
	}
}

// ParseAddress parses a decimal IOA string.
func (d *ICE104Decoder) ParseAddress(addr string) (uint32, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return 0, fmt.Errorf("empty IOA address")
	}
	v, err := strconv.ParseUint(addr, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid IOA %q: %w", addr, err)
	}
	if v > 0xFFFFFF {
		return 0, fmt.Errorf("IOA out of range: %d", v)
	}
	return uint32(v), nil
}

// PointMeta returns the (monitor TI, IOA) pair for a point definition.
func (d *ICE104Decoder) PointMeta(p model.Point) (asdu.TypeID, uint32, error) {
	ioa, err := d.ParseAddress(p.Address)
	if err != nil {
		return 0, 0, err
	}
	return d.resolveMonitorTypeID(p.Group, p.DataType), ioa, nil
}

// PointKey builds the shadow cache key for a base TI and IOA.
func (d *ICE104Decoder) PointKey(typeID asdu.TypeID, ioa uint32) string {
	return fmt.Sprintf("%d:%d", typeID, ioa)
}

// decodeASDU converts a monitoring ASDU into cached points.
// Non-monitoring ASDUs return an empty slice.
func (d *ICE104Decoder) decodeASDU(a *asdu.ASDU) []cachedPoint {
	decode := func(ti asdu.TypeID, items func() []cachedPoint) []cachedPoint {
		out := items()
		for i := range out {
			out[i].TypeID = ti
		}
		return out
	}

	switch a.Type {
	case asdu.M_SP_NA_1, asdu.M_SP_TA_1, asdu.M_SP_TB_1:
		return decode(asdu.M_SP_NA_1, func() []cachedPoint {
			items := a.GetSinglePoint()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: it.Value,
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_DP_NA_1, asdu.M_DP_TA_1, asdu.M_DP_TB_1:
		return decode(asdu.M_DP_NA_1, func() []cachedPoint {
			items := a.GetDoublePoint()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: int(it.Value),
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_ME_NA_1, asdu.M_ME_TA_1, asdu.M_ME_TD_1, asdu.M_ME_ND_1:
		return decode(asdu.M_ME_NA_1, func() []cachedPoint {
			items := a.GetMeasuredValueNormal()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: float64(it.Value) / 32768.0,
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_ME_NB_1, asdu.M_ME_TB_1, asdu.M_ME_TE_1:
		return decode(asdu.M_ME_NB_1, func() []cachedPoint {
			items := a.GetMeasuredValueScaled()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: it.Value,
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_ME_NC_1, asdu.M_ME_TC_1, asdu.M_ME_TF_1:
		return decode(asdu.M_ME_NC_1, func() []cachedPoint {
			items := a.GetMeasuredValueFloat()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: float64(it.Value),
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_IT_NA_1, asdu.M_IT_TA_1, asdu.M_IT_TB_1:
		return decode(asdu.M_IT_NA_1, func() []cachedPoint {
			items := a.GetIntegratedTotals()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: it.Value.CounterReading,
					Quality: "Good", TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_ST_NA_1, asdu.M_ST_TA_1, asdu.M_ST_TB_1:
		return decode(asdu.M_ST_NA_1, func() []cachedPoint {
			items := a.GetStepPosition()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: it.Value.Val,
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	case asdu.M_BO_NA_1, asdu.M_BO_TA_1, asdu.M_BO_TB_1:
		return decode(asdu.M_BO_NA_1, func() []cachedPoint {
			items := a.GetBitString32()
			out := make([]cachedPoint, 0, len(items))
			for _, it := range items {
				out = append(out, cachedPoint{
					IOA: uint32(it.Ioa), Value: it.Value,
					Quality: qualityOf(it.Qds), TS: it.Time,
				})
			}
			return out
		})
	default:
		return nil
	}
}

func qualityOf(qds asdu.QualityDescriptor) string {
	if qds&asdu.QDSInvalid != 0 || qds&asdu.QDSOverflow != 0 {
		return "Bad"
	}
	return "Good"
}

// ToModelValue renders a cached point as an edgeCore value.
func (d *ICE104Decoder) ToModelValue(p model.Point, cp cachedPoint) model.Value {
	return model.Value{
		PointID: p.ID,
		Value:   cp.Value,
		Quality: cp.Quality,
		TS:      cp.TS,
	}
}

// normalizeControlValue converts an arbitrary input value for the given
// control type. Returns (value, ok).
func normalizeControlValue(ti asdu.TypeID, value any) (any, bool) {
	switch ti {
	case asdu.C_SC_NA_1:
		return toBool(value)
	case asdu.C_DC_NA_1:
		return toDoubleCommand(value)
	case asdu.C_SE_NA_1:
		n, ok := toNormalize(value)
		return n, ok
	case asdu.C_SE_NB_1:
		return toScaled(value)
	case asdu.C_SE_NC_1:
		f, ok := toFloat(value)
		return float32(f), ok
	case asdu.C_RC_NA_1:
		return toStepCommand(value)
	case asdu.C_BO_NA_1:
		f, ok := toFloat(value)
		if !ok {
			return nil, false
		}
		return uint32(f), true
	default:
		return nil, false
	}
}

// toStepCommand maps an input value to a C_RC step command. Per the
// standard SCO bit encoding: 1=next step(down), 2=next step(up). bool
// true→up / false→down, numeric 1..3 used as-is.
func toStepCommand(value any) (asdu.StepCommand, bool) {
	switch v := value.(type) {
	case bool:
		if v {
			return asdu.SCOStepUP, true
		}
		return asdu.SCOStepDown, true
	case float64:
		if v >= 1 && v <= 3 {
			return asdu.StepCommand(int(v)), true
		}
		if v != 0 {
			return asdu.SCOStepUP, true
		}
		return asdu.SCOStepDown, true
	case int:
		if v >= 1 && v <= 3 {
			return asdu.StepCommand(v), true
		}
		if v != 0 {
			return asdu.SCOStepUP, true
		}
		return asdu.SCOStepDown, true
	case int64:
		if v >= 1 && v <= 3 {
			return asdu.StepCommand(int(v)), true
		}
		if v != 0 {
			return asdu.SCOStepUP, true
		}
		return asdu.SCOStepDown, true
	default:
		return asdu.SCOStepUP, true
	}
}

func toBool(value any) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case int:
		return v != 0, true
	case int64:
		return v != 0, true
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "1" || s == "true" || s == "on" || s == "yes", true
	default:
		return true, true
	}
}

// toDoubleCommand maps an input value to a C_DC DCO byte (control
// direction): 1=ON, 2=OFF. bool true→1/false→2, numeric 1..2 used as-is,
// anything else boolean-style.
func toDoubleCommand(value any) (asdu.DoubleCommand, bool) {
	switch v := value.(type) {
	case bool:
		if v {
			return asdu.DCOOn, true
		}
		return asdu.DCOOff, true
	case float64:
		if v >= 1 && v <= 3 {
			return asdu.DoubleCommand(int(v)), true
		}
		if v != 0 {
			return asdu.DCOOn, true
		}
		return asdu.DCOOff, true
	case int:
		if v >= 1 && v <= 3 {
			return asdu.DoubleCommand(v), true
		}
		if v != 0 {
			return asdu.DCOOn, true
		}
		return asdu.DCOOff, true
	case int64:
		if v >= 1 && v <= 3 {
			return asdu.DoubleCommand(v), true
		}
		if v != 0 {
			return asdu.DCOOn, true
		}
		return asdu.DCOOff, true
	default:
		return asdu.DCOOn, true
	}
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func toScaled(value any) (int16, bool) {
	f, ok := toFloat(value)
	if !ok {
		return 0, false
	}
	if f > math.MaxInt16 {
		return math.MaxInt16, true
	}
	if f < math.MinInt16 {
		return math.MinInt16, true
	}
	return int16(f), true
}

func toNormalize(value any) (asdu.Normalize, bool) {
	f, ok := toFloat(value)
	if !ok {
		return 0, false
	}
	scaled := f * 32768.0
	if scaled > math.MaxInt16 {
		return asdu.Normalize(math.MaxInt16), true
	}
	if scaled < math.MinInt16 {
		return asdu.Normalize(math.MinInt16), true
	}
	return asdu.Normalize(int16(scaled)), true
}
