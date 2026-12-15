package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/anviod/edgeCore/internal/model"
	"github.com/gofiber/fiber/v2"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
)

// ====== 导出 ======
// GET  /api/channels/:channelId/devices/export?format=json|xlsx
// GET  /api/channels/:channelId/devices/:deviceId/export?format=json|xlsx

func (s *Server) exportDeviceConfig(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	deviceID := c.Params("deviceId")
	format := strings.ToLower(c.Query("format", "json"))

	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}
	dev := s.cm.GetDevice(channelID, deviceID)
	if dev == nil {
		return c.Status(404).JSON(fiber.Map{"error": "device not found"})
	}

	if format == "xlsx" {
		return s.serveDeviceXLSX(c, ch, dev)
	}
	return s.serveDeviceJSON(c, ch, dev)
}

func (s *Server) exportChannelDevices(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	format := strings.ToLower(c.Query("format", "json"))

	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}
	ch2 := ch.DeepCopy()
	ch2.NodeRuntime = nil
	for i := range ch2.Devices {
		ch2.Devices[i].NodeRuntime = nil
	}
	if format == "xlsx" {
		return s.serveChannelXLSX(c, &ch2)
	}
	return s.serveChannelJSON(c, &ch2)
}

// ====== 导出结构体 ======

type exportPoint struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Address      string                 `json:"address"`
	DataType     string                 `json:"datatype"`
	ParseType    string                 `json:"parse_type,omitempty"`
	Scale        float64                `json:"scale"`
	Offset       float64                `json:"offset"`
	Format       string                 `json:"format,omitempty"`
	WordOrder    string                 `json:"word_order,omitempty"`
	ReadFormula  string                 `json:"read_formula,omitempty"`
	WriteFormula string                 `json:"write_formula,omitempty"`
	Unit         string                 `json:"unit"`
	ReadWrite    string                 `json:"readwrite"`
	Group        string                 `json:"group"`
	ScanClass    string                 `json:"scan_class,omitempty"`
	ReportMode   string                 `json:"report_mode"`
	Threshold    *model.ThresholdConfig `json:"threshold,omitempty"`
	RegisterType string                 `json:"register_type"`
	FunctionCode byte                   `json:"function_code"`
}

type exportChannel struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Protocol string         `json:"protocol"`
	Enable   bool           `json:"enable"`
	Config   map[string]any `json:"config,omitempty"`
}

type exportDevice struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Enable      bool           `json:"enable"`
	Interval    string         `json:"interval"`
	StationName string         `json:"station_name,omitempty"`
	StationCode string         `json:"station_code,omitempty"`
	RoomName    string         `json:"room_name,omitempty"`
	RoomCode    string         `json:"room_code,omitempty"`
	Config      map[string]any `json:"config"`
	Storage     model.DeviceStorage `json:"storage,omitempty"`
	Points      []exportPoint  `json:"points"`
}

func pointToExport(p model.Point) exportPoint {
	return exportPoint{
		ID:           p.ID,
		Name:         p.Name,
		Address:      p.Address,
		DataType:     p.DataType,
		ParseType:    p.ParseType,
		Scale:        p.Scale,
		Offset:       p.Offset,
		Format:       p.Format,
		WordOrder:    p.WordOrder,
		ReadFormula:  p.ReadFormula,
		WriteFormula: p.WriteFormula,
		Unit:         p.Unit,
		ReadWrite:    p.ReadWrite,
		Group:        p.Group,
		ScanClass:    p.ScanClass,
		ReportMode:   p.ReportMode,
		Threshold:    p.Threshold,
		RegisterType: p.RegisterType.String(),
		FunctionCode: p.FunctionCode,
	}
}

func channelToExport(ch model.Channel) exportChannel {
	return exportChannel{ID: ch.ID, Name: ch.Name, Protocol: ch.Protocol, Enable: ch.Enable, Config: ch.Config}
}

func deviceToExport(d model.Device) exportDevice {
	out := exportDevice{
		ID: d.ID, Name: d.Name, Enable: d.Enable,
		Interval:    time.Duration(d.Interval).String(),
		StationName: d.StationName, StationCode: d.StationCode,
		RoomName: d.RoomName, RoomCode: d.RoomCode,
		Config: d.Config, Storage: d.Storage,
	}
	for _, p := range d.Points {
		out.Points = append(out.Points, pointToExport(p))
	}
	return out
}

func sanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "unnamed"
	}
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	return r.Replace(s)
}

// ====== JSON 导出 ======

func (s *Server) serveDeviceJSON(c *fiber.Ctx, ch *model.Channel, dev *model.Device) error {
	out := struct {
		Schema     string       `json:"schema"`
		Version    string       `json:"version"`
		ExportedAt time.Time    `json:"exported_at"`
		Channel    exportChannel `json:"channel"`
		Device     exportDevice  `json:"device"`
	}{
		Schema: "edgecore.device-export", Version: "1",
		ExportedAt: time.Now().UTC(),
		Channel:    channelToExport(*ch),
		Device:     deviceToExport(*dev),
	}
	c.Set("Content-Type", "application/json; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf(
		"attachment; filename=\"device_%s_%s_%s.json\"",
		sanitizeFilename(ch.Name), sanitizeFilename(dev.Name), time.Now().Format("20060102")))
	return c.JSON(out)
}

func (s *Server) serveChannelJSON(c *fiber.Ctx, ch *model.Channel) error {
	out := struct {
		Schema     string         `json:"schema"`
		Version    string         `json:"version"`
		ExportedAt time.Time      `json:"exported_at"`
		Channel    exportChannel  `json:"channel"`
		Devices    []exportDevice `json:"devices"`
	}{
		Schema: "edgecore.channel-export", Version: "1",
		ExportedAt: time.Now().UTC(),
		Channel:    channelToExport(*ch),
	}
	for _, d := range ch.Devices {
		out.Devices = append(out.Devices, deviceToExport(d))
	}
	c.Set("Content-Type", "application/json; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf(
		"attachment; filename=\"channel_%s_%s_%s.json\"",
		sanitizeFilename(ch.ID), sanitizeFilename(ch.Name), time.Now().Format("20060102")))
	return c.JSON(out)
}

// ====== XLSX 导出 ======

// XLSX 表头定义：两 Sheet —— devices / points。字段顺序固定便于 Excel 直接对齐。

var deviceXLSXHeaders = []string{
	"设备ID", "设备名称", "启用", "采集间隔", "协议参数(JSON)",
	"局站名称", "局站编码", "机房名称", "机房编码", "存储启用", "存储策略",
}

var pointXLSXHeaders = []string{
	"设备ID", "设备名称", "点位ID", "点位名称",
	"寄存器类型", "功能码", "地址",
	"数据类型", "解析类型", "比例", "偏移", "格式", "字节序",
	"读公式", "写公式", "单位", "读写", "分组", "采集级别", "上报模式",
}

func writeXLSXSheet(f *excelize.File, sheet string, headers []string, rows [][]any) {
	_ = f.SetSheetRow(sheet, "A1", &headers)
	// 表头加粗 + 居中 + 底色
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#EEF2FF"}}})
	_ = f.SetCellStyle(sheet, "A1", string(rune('A'+len(headers)-1))+"1", bold)
	_ = f.SetSheetRow(sheet, "A2", &rows) // 数据从第 2 行开始
}

// setRows 批量写入多行（从第 2 行起）
func setRows(f *excelize.File, sheet string, rows [][]any) {
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		_ = f.SetSheetRow(sheet, cell, &r)
	}
}

func autoFitColumn(f *excelize.File, sheet string, headers []string) {
	for i := range headers {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(sheet, col, col, 18)
	}
	// 长字段加宽
	if len(headers) > 20 {
		_ = f.SetColWidth(sheet, "M", "M", 28) // 读公式
		_ = f.SetColWidth(sheet, "N", "N", 28) // 写公式
	}
}

func (s *Server) serveDeviceXLSX(c *fiber.Ctx, ch *model.Channel, dev *model.Device) error {
	f := buildXLSX([]model.Device{*dev})
	return sendXLSX(c, f, fmt.Sprintf("device_%s_%s", sanitizeFilename(ch.Name), sanitizeFilename(dev.Name)))
}

func (s *Server) serveChannelXLSX(c *fiber.Ctx, ch *model.Channel) error {
	f := buildXLSX(ch.Devices)
	return sendXLSX(c, f, fmt.Sprintf("channel_%s", sanitizeFilename(ch.Name)))
}

func buildXLSX(devices []model.Device) *excelize.File {
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Devices")
	f.NewSheet("Points")

	devRows := [][]any{}
	ptRows := [][]any{}
	for _, d := range devices {
		cfg, _ := json.Marshal(d.Config)
		devRows = append(devRows, []any{
			d.ID, d.Name, d.Enable, time.Duration(d.Interval).String(),
			string(cfg), d.StationName, d.StationCode, d.RoomName, d.RoomCode,
			d.Storage.Enable, d.Storage.Strategy,
		})
		for _, p := range d.Points {
			ptRows = append(ptRows, []any{
				d.ID, d.Name, p.ID, p.Name, p.RegisterType.String(),
				p.FunctionCode, p.Address,
				p.DataType, p.ParseType, p.Scale, p.Offset,
				p.Format, p.WordOrder, p.ReadFormula, p.WriteFormula,
				p.Unit, p.ReadWrite, p.Group, p.ScanClass, p.ReportMode,
			})
		}
	}
	writeXLSXSheet(f, "Devices", deviceXLSXHeaders, [][]any{})
	setRows(f, "Devices", devRows)
	autoFitColumn(f, "Devices", deviceXLSXHeaders)

	writeXLSXSheet(f, "Points", pointXLSXHeaders, [][]any{})
	setRows(f, "Points", ptRows)
	autoFitColumn(f, "Points", pointXLSXHeaders)
	// Devices sheet 保持激活
	f.SetActiveSheet(0)
	return f
}

func sendXLSX(c *fiber.Ctx, f *excelize.File, baseName string) error {
	// 移除空 data row（buildXLSX 里先写了一行 nil row）
	_ = f.DeleteSheet("Sheet1") // 已改名，安全跳过
	// 把默认空行覆盖：excelize 里 SetSheetRow(A2, [][]any{}) 会把第二行写成空白
	// 这里简单返回 buffer
	buf, err := f.WriteToBuffer()
	if err != nil {
		return err
	}
	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf(
		"attachment; filename=\"%s_%s.xlsx\"", baseName, time.Now().Format("20060102")))
	return c.Send(buf.Bytes())
}

// ====== 导入 ======
// POST /api/channels/:channelId/devices/:deviceId/import  (单设备)
// POST /api/channels/:channelId/devices/import           (通道全量)
// body: 文件上传 multipart field=file 或直接 raw body；query: replace=true|false

func (s *Server) importDeviceConfig(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	deviceID := c.Params("deviceId")
	replace := strings.EqualFold(c.Query("replace", "false"), "true")

	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}
	dev := s.cm.GetDevice(channelID, deviceID)
	if dev == nil {
		return c.Status(404).JSON(fiber.Map{"error": "device not found"})
	}

	body := readUploadedBody(c)
	if len(body) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "empty file: upload .json or .xlsx"})
	}

	payload, err := parseDeviceImportBody(body, ch.Protocol)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "parse failed: " + err.Error()})
	}
	payload.Device.ID = deviceID
	payload.Device.Name = dev.Name

	if err := payload.validate(); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "validation failed: " + err.Error()})
	}
	if !replace {
		conflicts := payload.findDevicePointConflicts(dev)
		if len(conflicts) > 0 {
			return c.Status(409).JSON(fiber.Map{
				"error":     "conflict with existing points",
				"conflicts": conflicts,
				"hint":      "send replace=true to overwrite",
			})
		}
	}

	if err := s.applyDeviceImport(channelID, dev, payload, replace); err != nil {
		zap.L().Error("[import] apply failed", zap.Error(err))
		return c.Status(500).JSON(fiber.Map{"error": "apply failed: " + err.Error()})
	}
	return c.JSON(fiber.Map{
		"ok": true, "channel_id": channelID, "device_id": deviceID,
		"points": len(payload.Device.Points), "replace": replace,
	})
}

func (s *Server) importChannelDevices(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	replace := strings.EqualFold(c.Query("replace", "false"), "true")
	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}

	body := readUploadedBody(c)
	if len(body) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "empty file"})
	}

	payload, err := parseChannelImportBody(body, ch.Protocol)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "parse failed: " + err.Error()})
	}
	if err := payload.validate(); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "validation failed: " + err.Error()})
	}

	stats := struct{ created, updated, failed int }{}
	var errs []string
	for _, d := range payload.Devices {
		existing := s.cm.GetDevice(channelID, d.ID)
		md := makeModelDevice(d, ch.Protocol)
		if existing == nil {
			if err := s.cm.AddDevice(channelID, &md); err != nil {
				stats.failed++; errs = append(errs, fmt.Sprintf("%s: %v", d.ID, err))
				continue
			}
			stats.created++
			continue
		}
		if replace {
			oldIDs := collectPointIDs(existing.Points)
			if len(oldIDs) > 0 {
				if err := s.cm.RemovePoints(channelID, d.ID, oldIDs); err != nil {
					stats.failed++; errs = append(errs, fmt.Sprintf("%s clear: %v", d.ID, err))
					continue
				}
			}
			md.Points = nil
			if err := s.cm.UpdateDevice(channelID, &md); err != nil {
				stats.failed++; errs = append(errs, fmt.Sprintf("%s: %v", d.ID, err))
				continue
			}
			if err := s.cm.AddPoints(channelID, d.ID, makeModelPoints(d.Points)); err != nil {
				stats.failed++; errs = append(errs, fmt.Sprintf("%s points: %v", d.ID, err))
				continue
			}
		} else {
			md.Points = nil
			if err := s.cm.UpdateDevice(channelID, &md); err != nil {
				stats.failed++; errs = append(errs, fmt.Sprintf("%s: %v", d.ID, err))
				continue
			}
			if len(d.Points) > 0 {
				if err := s.cm.AddPoints(channelID, d.ID, makeModelPoints(d.Points)); err != nil {
					stats.failed++; errs = append(errs, fmt.Sprintf("%s points: %v", d.ID, err))
					continue
				}
			}
		}
		stats.updated++
	}
	return c.JSON(fiber.Map{
		"ok": true, "created": stats.created, "updated": stats.updated,
		"failed": stats.failed, "errors": errs,
	})
}

// ====== 解析 ======

type importDevicePayload struct{ Device importDevice }
type importChannelPayload struct{ Devices []importDevice }

type importDevice struct {
	ID          string
	Name        string
	Enable      bool
	Interval    string
	StationName string
	StationCode string
	RoomName    string
	RoomCode    string
	Config      map[string]any
	Storage     model.DeviceStorage
	Points      []importPoint
}
type importPoint struct {
	ID, Name, Address, DataType, ParseType, Format, WordOrder string
	ReadFormula, WriteFormula, Unit, Group, ScanClass, ReportMode string
	ReadWrite    string
	RegisterType string
	Scale, Offset float64
	FunctionCode byte
	Warnings     []string // 字段级映射/归一化警告，仅 preview 时填充
}

func readUploadedBody(c *fiber.Ctx) []byte {
	// multipart 上传必须优先取文件：c.Body() 对 multipart 返回原始表单体，
	// 其开头既不是 JSON 也不是 PK 魔数，会被误判为 unknown file。
	if fh, err := c.FormFile("file"); err == nil {
		f, _ := fh.Open()
		buf, _ := io.ReadAll(f)
		_ = f.Close()
		if len(buf) > 0 {
			return buf
		}
	}
	if b := c.Body(); len(b) > 0 {
		return b
	}
	return nil
}

func isJSONBody(b []byte) bool { return len(b) > 0 && (b[0] == '{' || b[0] == '[') }
func isXLSXBody(b []byte) bool {
	// XLSX 是 ZIP，魔数 PK\x03\x04
	return len(b) > 4 && b[0] == 'P' && b[1] == 'K' && b[2] == 3 && b[3] == 4
}

// parseDeviceImportBody 自动识别 JSON / XLSX
func parseDeviceImportBody(body []byte, protocol string) (*importDevicePayload, error) {
	if isJSONBody(body) {
		return parseDeviceJSON(body)
	}
	if isXLSXBody(body) {
		return parseDeviceXLSX(body, protocol)
	}
	return nil, fmt.Errorf("unknown file (expect .json / .xlsx)")
}

func parseChannelImportBody(body []byte, protocol string) (*importChannelPayload, error) {
	if isJSONBody(body) {
		return parseChannelJSON(body)
	}
	if isXLSXBody(body) {
		return parseChannelXLSX(body, protocol)
	}
	return nil, fmt.Errorf("unknown file (expect .json / .xlsx)")
}

// --- JSON ---
func parseDeviceJSON(body []byte) (*importDevicePayload, error) {
	var out importDevicePayload
	// 优先完整备份结构
	var wrapper struct {
		Device importDevice `json:"device"`
	}
	if err := json.Unmarshal(body, &wrapper); err == nil && wrapper.Device.ID != "" {
		out.Device = wrapper.Device
		return &out, nil
	}
	// 直接设备 JSON
	if err := json.Unmarshal(body, &out.Device); err == nil && out.Device.ID != "" {
		return &out, nil
	}
	return nil, fmt.Errorf("invalid JSON: missing device.id")
}

func parseChannelJSON(body []byte) (*importChannelPayload, error) {
	var out importChannelPayload
	var wrapper struct {
		Devices []importDevice `json:"devices"`
	}
	if err := json.Unmarshal(body, &wrapper); err == nil && len(wrapper.Devices) > 0 {
		out.Devices = wrapper.Devices
		return &out, nil
	}
	if err := json.Unmarshal(body, &out.Devices); err == nil && len(out.Devices) > 0 {
		return &out, nil
	}
	return nil, fmt.Errorf("channel JSON missing devices")
}

// --- XLSX ---
func parseDeviceXLSX(body []byte, protocol string) (*importDevicePayload, error) {
	devices, err := parseXLSX(body, protocol)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return nil, fmt.Errorf("xlsx has no device rows")
	}
	// 单设备导入：取第一台，其余点位合并
	first := devices[0]
	merged := first
	for _, d := range devices[1:] {
		merged.Points = append(merged.Points, d.Points...)
	}
	return &importDevicePayload{Device: merged}, nil
}

func parseChannelXLSX(body []byte, protocol string) (*importChannelPayload, error) {
	devices, err := parseXLSX(body, protocol)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return nil, fmt.Errorf("xlsx has no devices")
	}
	return &importChannelPayload{Devices: devices}, nil
}

// parseXLSX 从 Excel 文件解析 devices + points 两张表，按设备 ID 聚合。
func parseXLSX(body []byte, protocol string) ([]importDevice, error) {
	f, err := excelize.OpenReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("xlsx: %w", err)
	}
	defer f.Close()

	devSheet := firstSheetNamed(f, "Devices", "devices", "设备")
	ptSheet := firstSheetNamed(f, "Points", "points", "点位")

	// 先建 devices 映射
	byID := map[string]*importDevice{}
	if devSheet != "" {
		rows, err := f.GetRows(devSheet)
		if err != nil {
			return nil, err
		}
		hdrs := headerIndex(rows[0])
		for _, r := range rows[1:] {
			id := colStr(r, hdrs, "设备ID", "设备ID")
			if id == "" {
				continue
			}
			interval := colStr(r, hdrs, "采集间隔", "interval")
			if interval == "" {
				interval = "10s"
			}
			byID[id] = &importDevice{
				ID:          id,
				Name:        colStr(r, hdrs, "设备名称", "name"),
				Enable:      strings.EqualFold(colStr(r, hdrs, "启用", "enable"), "true"),
				Interval:    interval,
				StationName: colStr(r, hdrs, "局站名称", "station_name"),
				StationCode: colStr(r, hdrs, "局站编码", "station_code"),
				RoomName:    colStr(r, hdrs, "机房名称", "room_name"),
				RoomCode:    colStr(r, hdrs, "机房编码", "room_code"),
				Config:      parseConfigJSON(colStr(r, hdrs, "协议参数(JSON)", "config")),
			}
		}
	}

	// Points 表
	if ptSheet != "" {
		rows, err := f.GetRows(ptSheet)
		if err != nil {
			return nil, err
		}
		hdrs := headerIndex(rows[0])
		for _, r := range rows[1:] {
			devID := colStr(r, hdrs, "设备ID", "device_id")
			if devID == "" {
				continue
			}
			devName := colStr(r, hdrs, "设备名称", "device_name")
			if _, ok := byID[devID]; !ok {
				byID[devID] = &importDevice{ID: devID, Name: devName}
			}
			fc, _ := strconv.Atoi(colStr(r, hdrs, "功能码", "function_code"))
			byID[devID].Points = append(byID[devID].Points, importPoint{
				ID:           colStr(r, hdrs, "点位ID", "id"),
				Name:         colStr(r, hdrs, "点位名称", "name"),
				Address:      colStr(r, hdrs, "地址", "address"),
				DataType:     colStr(r, hdrs, "数据类型", "datatype"),
				ParseType:    colStr(r, hdrs, "解析类型", "parse_type"),
				RegisterType: colStr(r, hdrs, "寄存器类型", "register_type"),
				FunctionCode: byte(fc),
				Format:       colStr(r, hdrs, "格式", "format"),
				WordOrder:    colStr(r, hdrs, "字节序", "word_order"),
				ReadFormula:  colStr(r, hdrs, "读公式", "read_formula"),
				WriteFormula: colStr(r, hdrs, "写公式", "write_formula"),
				Unit:         colStr(r, hdrs, "单位", "unit"),
				ReadWrite:    colStr(r, hdrs, "读写", "readwrite"),
				Group:        colStr(r, hdrs, "分组", "group"),
				ScanClass:    colStr(r, hdrs, "采集级别", "scan_class"),
				ReportMode:   colStr(r, hdrs, "上报模式", "report_mode"),
				// Scale/Offset 数字列留 0；Excel 可选，不强制
			})
		}
	}

	// 归一化 + 字段级警告：填充默认值、修正枚举值时记录下来让前端提示
	// 寄存器类型/功能码默认填充只对 Modbus 协议生效；IEC104 等其它协议的
	// 导出回读里这两列是零值回显（RegHolding=0），不应被 mutation，否则
	// 一致性比对会把每个点位判为字段变化。
	modbusLike := strings.Contains(strings.ToLower(protocol), "modbus")
	for id, d := range byID {
		for i := range d.Points {
			pt := &d.Points[i]
			if pt.RegisterType == "" && modbusLike {
				pt.RegisterType = "Holding Registers"
				pt.Warnings = append(pt.Warnings, "寄存器类型未指定，按保持寄存器处理")
			}
			if pt.FunctionCode == 0 && modbusLike {
				rt := model.ParseRegisterType(pt.RegisterType)
				if rt != model.RegCustom {
					pt.FunctionCode = rt.Code()
					pt.Warnings = append(pt.Warnings, fmt.Sprintf("功能码未指定，按 %s 默认 %d", pt.RegisterType, pt.FunctionCode))
				}
			}
			if pt.DataType == "" {
				pt.DataType = "int16"
				pt.Warnings = append(pt.Warnings, "数据类型未指定，按 int16 处理")
			}
			if pt.ReadWrite == "" {
				pt.ReadWrite = "R"
				pt.Warnings = append(pt.Warnings, "读写权限未指定，默认只读 R")
			}
		}
		byID[id] = d
	}

	out := make([]importDevice, 0, len(byID))
	for _, d := range byID {
		out = append(out, *d)
	}
	return out, nil
}

func firstSheetNamed(f *excelize.File, names ...string) string {
	for _, n := range names {
		if _, err := f.GetRows(n); err == nil {
			return n
		}
	}
	// 退化：只带 Points 表也能解析
	for _, n := range f.GetSheetList() {
		return n // 返回第一张
	}
	return ""
}

func headerIndex(row []string) map[string]int {
	m := map[string]int{}
	for i, h := range row {
		m[strings.TrimSpace(h)] = i
	}
	return m
}

func colStr(row []string, idx map[string]int, key, alt string) string {
	if i, ok := idx[key]; ok && i < len(row) {
		return strings.TrimSpace(row[i])
	}
	if alt != "" {
		if i, ok := idx[alt]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
	}
	return ""
}

func parseConfigJSON(s string) map[string]any {
	s = strings.TrimSpace(s)
	if s == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return map[string]any{}
	}
	return m
}

// ====== 校验 ======

func (p *importDevicePayload) validate() error {
	if p.Device.ID == "" {
		return fmt.Errorf("device.id is required")
	}
	seen := map[string]struct{}{}
	for i, pt := range p.Device.Points {
		if pt.Address == "" {
			return fmt.Errorf("points[%d].address is required", i)
		}
		if pt.ID == "" {
			pt.ID = fmt.Sprintf("pt_%s_%d", strings.TrimSpace(pt.Address), i)
			p.Device.Points[i] = pt
		}
		if _, dup := seen[pt.ID]; dup {
			return fmt.Errorf("duplicate point id %q", pt.ID)
		}
		seen[pt.ID] = struct{}{}
	}
	return nil
}

func (p *importChannelPayload) validate() error {
	if len(p.Devices) == 0 {
		return fmt.Errorf("no devices")
	}
	seen := map[string]struct{}{}
	for _, d := range p.Devices {
		if d.ID == "" {
			return fmt.Errorf("device.id missing for one of the %d devices", len(p.Devices))
		}
		if _, dup := seen[d.ID]; dup {
			return fmt.Errorf("duplicate device id %q", d.ID)
		}
		seen[d.ID] = struct{}{}
	}
	return nil
}

// findDevicePointConflicts is the consistency check for "export → re-import":
// a point with the same ID and identical fields is consistent (no conflict);
// same ID with differing fields is a conflict; a new ID is a merge-add.
func (p *importDevicePayload) findDevicePointConflicts(existing *model.Device) []string {
	existingByID := make(map[string]*model.Point, len(existing.Points))
	existingSig := make(map[string]string, len(existing.Points)) // group+address -> id
	for i := range existing.Points {
		pt := &existing.Points[i]
		existingByID[pt.ID] = pt
		existingSig[strings.ToLower(pt.Group)+"|"+pt.Address] = pt.ID
	}

	var conflicts []string
	for _, in := range makeModelPoints(p.Device.Points) {
		if in.ID == "" {
			continue
		}
		if diff := pointFieldDiff(existingByID[in.ID], in); len(diff) > 0 {
			conflicts = append(conflicts, fmt.Sprintf(
				"point %q fields differ: %s", in.ID, strings.Join(diff, ", ")))
			continue
		}
		// ID 一致且字段一致：再查同地址被改挂到别的 ID 的情况
		key := strings.ToLower(in.Group) + "|" + in.Address
		if owner, ok := existingSig[key]; ok && owner != in.ID {
			conflicts = append(conflicts, fmt.Sprintf(
				"address %q (group %s) is bound to point %q, not %q",
				in.Address, in.Group, owner, in.ID))
		}
	}
	return conflicts
}

// pointFieldDiff returns the labels of fields that differ between the stored
// point and the imported one. cur == nil means the point is new.
func pointFieldDiff(cur *model.Point, in model.Point) []string {
	if cur == nil {
		return nil
	}
	eq := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
	type cmp struct{ label string; same bool }
	// function_code: 0 表示「未配置」（RegHolding=0 是零值，非 Modbus 协议恒如此）。
	// 回读表会被默认填充为寄存器类型默认码，语义等价，不视为字段变化。
	fcSame := cur.FunctionCode == in.FunctionCode ||
		(cur.FunctionCode == 0 && in.FunctionCode == in.RegisterType.FunctionCode())
	checks := []cmp{
		{"name", eq(cur.Name, in.Name)},
		{"address", eq(cur.Address, in.Address)},
		{"datatype", eq(cur.DataType, in.DataType)},
		{"parse_type", eq(cur.ParseType, in.ParseType)},
		{"format", eq(cur.Format, in.Format)},
		{"word_order", eq(cur.WordOrder, in.WordOrder)},
		{"read_formula", eq(cur.ReadFormula, in.ReadFormula)},
		{"write_formula", eq(cur.WriteFormula, in.WriteFormula)},
		{"unit", eq(cur.Unit, in.Unit)},
		{"readwrite", eq(cur.ReadWrite, in.ReadWrite)},
		{"group", eq(cur.Group, in.Group)},
		{"scan_class", eq(cur.ScanClass, in.ScanClass)},
		{"report_mode", eq(cur.ReportMode, in.ReportMode)},
		{"scale", math.Abs(cur.Scale-in.Scale) < 1e-9},
		{"offset", math.Abs(cur.Offset-in.Offset) < 1e-9},
		{"register_type", cur.RegisterType == in.RegisterType},
		{"function_code", fcSame},
	}
	var diff []string
	for _, c := range checks {
		if !c.same {
			diff = append(diff, c.label)
		}
	}
	return diff
}

// ====== 应用 ======

func (s *Server) applyDeviceImport(channelID string, existing *model.Device, p *importDevicePayload, replace bool) error {
	md := makeModelDevice(p.Device, "")
	md.ID = existing.ID
	md.Name = existing.Name
	md.Points = nil
	if err := s.cm.UpdateDevice(channelID, &md); err != nil {
		return err
	}
	incoming := makeModelPoints(p.Device.Points)
	if len(incoming) == 0 {
		return nil
	}
	if replace {
		oldIDs := collectPointIDs(existing.Points)
		if len(oldIDs) > 0 {
			if err := s.cm.RemovePoints(channelID, existing.ID, oldIDs); err != nil {
				return fmt.Errorf("clear points: %w", err)
			}
		}
	}
	if err := s.cm.AddPoints(channelID, existing.ID, incoming); err != nil {
		return err
	}
	return nil
}

func collectPointIDs(pts []model.Point) []string {
	out := make([]string, 0, len(pts))
	for _, p := range pts {
		if p.ID != "" {
			out = append(out, p.ID)
		}
	}
	return out
}

func makeModelDevice(d importDevice, protocol string) model.Device {
	interval := model.Duration(10 * time.Second)
	if d.Interval != "" {
		if parsed, err := time.ParseDuration(strings.TrimSpace(d.Interval)); err == nil {
			interval = model.Duration(parsed)
		}
	}
	cfg := d.Config
	if cfg == nil {
		cfg = map[string]any{}
	}
	return model.Device{
		ID: d.ID, Name: d.Name, Enable: true,
		Interval: interval,
		StationName: d.StationName, StationCode: d.StationCode,
		RoomName: d.RoomName, RoomCode: d.RoomCode,
		Config: cfg, Storage: d.Storage,
		Points: makeModelPoints(d.Points),
	}
}

func makeModelPoints(src []importPoint) []model.Point {
	out := make([]model.Point, 0, len(src))
	for _, ip := range src {
		p := model.Point{
			ID:           ip.ID,
			Name:         ip.Name,
			Address:      ip.Address,
			DataType:     ip.DataType,
			ParseType:    ip.ParseType,
			Format:       ip.Format,
			WordOrder:    ip.WordOrder,
			ReadFormula:  ip.ReadFormula,
			WriteFormula: ip.WriteFormula,
			Unit:         ip.Unit,
			ReadWrite:    ip.ReadWrite,
			Group:        ip.Group,
			ScanClass:    ip.ScanClass,
			ReportMode:   ip.ReportMode,
			RegisterType: model.ParseRegisterType(ip.RegisterType),
			FunctionCode: ip.FunctionCode,
		}
		_ = model.EnsurePointID(&p)
		out = append(out, p)
	}
	return out
}

// ====== 预览（不落库） ======

type previewRow struct {
	DeviceID     string   `json:"device_id"`
	DeviceName   string   `json:"device_name"`
	PointID      string   `json:"point_id"`
	PointName    string   `json:"point_name"`
	Address      string   `json:"address"`
	DataType     string   `json:"datatype"`
	ParseType    string   `json:"parse_type,omitempty"`
	RegisterType string   `json:"register_type"`
	FunctionCode byte     `json:"function_code"`
	ReadWrite    string   `json:"readwrite"`
	Warnings     []string `json:"warnings,omitempty"`
}

type importPreview struct {
	Devices       []importDevice `json:"devices"` // 归一化后的完整数据
	Rows          []previewRow   `json:"rows"`    // 便于前端直接展示的扁平表
	TotalDevices  int            `json:"total_devices"`
	TotalPoints   int            `json:"total_points"`
	Warnings      []string       `json:"warnings"`      // 文件级警告
	Conflicts     []string       `json:"conflicts"`     // 与现有点位的冲突
	DeviceExists  map[string]bool `json:"device_exists"` // 每个设备是否已存在于通道
	DevicePoints  map[string]int `json:"existing_points"` // 每个设备现有点位数量
	ReplaceSuggest bool          `json:"replace_suggest"` // 建议 replace 的情况
}

func (s *Server) previewDeviceImport(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	deviceID := c.Params("deviceId")
	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}
	dev := s.cm.GetDevice(channelID, deviceID)
	if dev == nil {
		return c.Status(404).JSON(fiber.Map{"error": "device not found"})
	}

	body := readUploadedBody(c)
	if len(body) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "empty file"})
	}
	payload, err := parseDeviceImportBody(body, ch.Protocol)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "parse failed: " + err.Error()})
	}
	payload.Device.ID = deviceID
	payload.Device.Name = dev.Name

	pv := buildPreviewFromDevicePayload(payload, dev)
	return c.JSON(pv)
}

func (s *Server) previewChannelImport(c *fiber.Ctx) error {
	channelID := c.Params("channelId")
	ch := s.cm.GetChannel(channelID)
	if ch == nil {
		return c.Status(404).JSON(fiber.Map{"error": "channel not found"})
	}

	body := readUploadedBody(c)
	if len(body) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "empty file"})
	}
	payload, err := parseChannelImportBody(body, ch.Protocol)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "parse failed: " + err.Error()})
	}

	pv := buildPreviewFromChannelPayload(payload, ch)
	return c.JSON(pv)
}

func buildPreviewFromDevicePayload(payload *importDevicePayload, dev *model.Device) *importPreview {
	pv := &importPreview{}
	pv.Devices = []importDevice{payload.Device}
	pv.TotalDevices = 1
	pv.DeviceExists = map[string]bool{dev.ID: true}
	pv.DevicePoints = map[string]int{dev.ID: len(dev.Points)}

	pv.Conflicts = payload.findDevicePointConflicts(dev)
	if len(pv.Conflicts) > 0 && len(payload.Device.Points) > len(dev.Points) {
		pv.ReplaceSuggest = true
	}

	for _, pt := range payload.Device.Points {
		pv.Rows = append(pv.Rows, previewRow{
			DeviceID: dev.ID, DeviceName: dev.Name,
			PointID: pt.ID, PointName: pt.Name,
			Address: pt.Address, DataType: pt.DataType, ParseType: pt.ParseType,
			RegisterType: pt.RegisterType, FunctionCode: pt.FunctionCode,
			ReadWrite: pt.ReadWrite, Warnings: pt.Warnings,
		})
		pv.Warnings = append(pv.Warnings, pt.Warnings...)
	}
	pv.TotalPoints = len(payload.Device.Points)
	return pv
}

func buildPreviewFromChannelPayload(payload *importChannelPayload, ch *model.Channel) *importPreview {
	pv := &importPreview{}
	pv.Devices = payload.Devices
	pv.TotalDevices = len(payload.Devices)
	pv.DeviceExists = map[string]bool{}
	pv.DevicePoints = map[string]int{}

	for _, d := range ch.Devices {
		pv.DevicePoints[d.ID] = len(d.Points)
	}
	totalConflicts := 0
	for _, d := range payload.Devices {
		var existing *model.Device
		for i := range ch.Devices {
			if ch.Devices[i].ID == d.ID {
				existing = &ch.Devices[i]
				break
			}
		}
		if existing != nil {
			pv.DeviceExists[d.ID] = true
			totalConflicts += conflictCount(existing, d)
		}
		for _, pt := range d.Points {
			pv.Rows = append(pv.Rows, previewRow{
				DeviceID: d.ID, DeviceName: d.Name,
				PointID: pt.ID, PointName: pt.Name,
				Address: pt.Address, DataType: pt.DataType, ParseType: pt.ParseType,
				RegisterType: pt.RegisterType, FunctionCode: pt.FunctionCode,
				ReadWrite: pt.ReadWrite, Warnings: pt.Warnings,
			})
			pv.Warnings = append(pv.Warnings, pt.Warnings...)
		}
	}
	if totalConflicts > 0 {
		pv.ReplaceSuggest = true
		pv.Conflicts = append(pv.Conflicts, fmt.Sprintf("检测到 %d 个与现有点位重叠的记录", totalConflicts))
	}
	pv.TotalPoints = len(pv.Rows)
	return pv
}

func conflictCount(existing *model.Device, incoming importDevice) int {
	type sig struct{ rt, fc, addr string }
	existingID := map[string]struct{}{}
	existingSig := map[sig]struct{}{}
	for _, pt := range existing.Points {
		existingID[pt.ID] = struct{}{}
		existingSig[sig{pt.RegisterType.String(), fmt.Sprintf("%d", pt.FunctionCode), pt.Address}] = struct{}{}
	}
	n := 0
	for _, pt := range incoming.Points {
		if _, dup := existingID[pt.ID]; dup {
			n++
		}
		if _, dup := existingSig[sig{pt.RegisterType, fmt.Sprintf("%d", pt.FunctionCode), pt.Address}]; dup {
			n++
		}
	}
	return n
}
