package server

import (
	"testing"

	"github.com/anviod/edgeCore/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseDeviceJSONWrapper covers the {"device": {...}} wrapper form used by
// the export/backup format. Regression: the wrapper was unmarshalled into a
// throwaway temp struct, so out.Device stayed empty and every wrapper import
// failed with "missing device.id".
func TestParseDeviceJSONWrapper(t *testing.T) {
	body := []byte(`{"device":{"id":"dev-x","name":"n","points":[{"id":"p1","address":"1","datatype":"FLOAT","group":"M_ME_NC_1","readwrite":"read"}]}}`)
	p, err := parseDeviceJSON(body)
	require.NoError(t, err)
	assert.Equal(t, "dev-x", p.Device.ID)
	require.Len(t, p.Device.Points, 1)
	assert.Equal(t, "p1", p.Device.Points[0].ID)
}

// TestParseChannelJSONWrapper covers the {"devices": [...]} wrapper form.
func TestParseChannelJSONWrapper(t *testing.T) {
	body := []byte(`{"devices":[{"id":"d1","points":[]},{"id":"d2","points":[]}]}`)
	p, err := parseChannelJSON(body)
	require.NoError(t, err)
	require.Len(t, p.Devices, 2)
	assert.Equal(t, "d1", p.Devices[0].ID)
}

// TestParseDeviceJSONBare keeps the bare-device form working.
func TestParseDeviceJSONBare(t *testing.T) {
	body := []byte(`{"id":"dev-y","points":[]}`)
	p, err := parseDeviceJSON(body)
	require.NoError(t, err)
	assert.Equal(t, "dev-y", p.Device.ID)
}

// TestFindDevicePointConflictsConsistency covers the export→re-import
// consistency semantics: identical point = consistent, same ID with differing
// fields = conflict, new ID = merge-add, address rebind = conflict.
func TestFindDevicePointConflictsConsistency(t *testing.T) {
	existing := &model.Device{ID: "dev-x", Points: []model.Point{
		{ID: "p1", Name: "n1", Address: "1", DataType: "float32", Group: "M_ME_NC_1", ReadWrite: "read", Scale: 0, Offset: 0},
		{ID: "p2", Name: "n2", Address: "2", DataType: "bool", Group: "M_SP_NA_1", ReadWrite: "read"},
	}}

	mk := func(points map[string]map[string]any) *importDevicePayload {
		var pts []importPoint
		for id, f := range points {
			pts = append(pts, importPoint{
				ID:   id,
				Name: f["name"].(string), Address: f["address"].(string),
				DataType: f["datatype"].(string), Group: f["group"].(string),
				ReadWrite: f["readwrite"].(string),
			})
		}
		return &importDevicePayload{Device: importDevice{ID: "dev-x", Points: pts}}
	}

	// 完全一致 → 无冲突
	same := mk(map[string]map[string]any{
		"p1": {"name": "n1", "address": "1", "datatype": "float32", "group": "M_ME_NC_1", "readwrite": "read"},
		"p2": {"name": "n2", "address": "2", "datatype": "bool", "group": "M_SP_NA_1", "readwrite": "read"},
		"p3": {"name": "n3", "address": "3", "datatype": "float32", "group": "M_ME_NC_1", "readwrite": "read"},
	})
	assert.Empty(t, same.findDevicePointConflicts(existing), "identical points must be consistent")

	// 同 ID 字段不同 → 冲突
	changed := mk(map[string]map[string]any{
		"p1": {"name": "n1", "address": "1", "datatype": "float32", "group": "M_ME_NC_1", "readwrite": "write"},
	})
	conf := changed.findDevicePointConflicts(existing)
	require.Len(t, conf, 1)
	assert.Contains(t, conf[0], "readwrite")

	// 同地址挂到不同 ID → 冲突
	rebind := mk(map[string]map[string]any{
		"p9": {"name": "n1", "address": "1", "datatype": "float32", "group": "M_ME_NC_1", "readwrite": "read"},
	})
	conf = rebind.findDevicePointConflicts(existing)
	require.Len(t, conf, 1)
	assert.Contains(t, conf[0], "bound to point")
}
