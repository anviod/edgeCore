package logger

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// LogBroadcaster handles broadcasting log messages to WebSocket subscribers
type LogBroadcaster struct {
	mu          sync.RWMutex
	subscribers map[chan []byte]struct{}
}

func NewLogBroadcaster() *LogBroadcaster {
	return &LogBroadcaster{
		subscribers: make(map[chan []byte]struct{}),
	}
}

// Write implements io.Writer to broadcast logs
func (b *LogBroadcaster) Write(p []byte) (n int, err error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	// Create a copy of the data to avoid race conditions
	data := make([]byte, len(p))
	copy(data, p)

	for ch := range b.subscribers {
		select {
		case ch <- data:
		default:
			// Drop message if subscriber is slow
		}
	}
	return len(p), nil
}

func (b *LogBroadcaster) Subscribe() chan []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan []byte, 100) // Buffer 100 logs
	b.subscribers[ch] = struct{}{}
	return ch
}

func (b *LogBroadcaster) Unsubscribe(ch chan []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subscribers[ch]; ok {
		delete(b.subscribers, ch)
		close(ch)
	}
}

// ErrWriterClosed is returned by Write once the writer has been closed.
var ErrWriterClosed = errors.New("async rotate writer is closed")

// AsyncRotateWriter implements io.Writer with async, batch, and drop capabilities
type AsyncRotateWriter struct {
	filename string
	maxSize  int64

	ch      chan []byte
	file    *os.File
	size    int64
	dropCnt atomic.Uint64

	closeCh chan struct{}
	// done 在写协程排空队列并退出后关闭，Close 借此等待尾部日志落盘
	done chan struct{}

	// mu 保证 Write 与 Close 互斥：Close 拿到写锁后不会再接受新日志，
	// 写协程此时看到的队列就是全部已接收日志
	mu        sync.RWMutex
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

// NewAsyncRotateWriter creates a new AsyncRotateWriter
func NewAsyncRotateWriter(filename string, maxSizeMB int, buffer int) *AsyncRotateWriter {
	w := &AsyncRotateWriter{
		filename: filename,
		maxSize:  int64(maxSizeMB) * 1024 * 1024,
		ch:       make(chan []byte, buffer),
		closeCh:  make(chan struct{}),
		done:     make(chan struct{}),
	}

	w.openFile()
	go w.loop()

	return w
}

// openFile opens the log file for writing
func (w *AsyncRotateWriter) openFile() error {
	// Ensure directory exists
	if err := os.MkdirAll(filepath.Dir(w.filename), 0755); err != nil {
		return err
	}

	// Open file in append mode
	f, err := os.OpenFile(w.filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}

	// Get current file size
	info, err := f.Stat()
	if err == nil {
		w.size = info.Size()
	}

	// Close old file if exists
	if w.file != nil {
		w.file.Close()
	}

	w.file = f
	return nil
}

// rotate rotates the log file
func (w *AsyncRotateWriter) rotate() error {
	// Close current file
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}

	// Create archive filename
	timestamp := time.Now().Format("20060102_150405")
	ext := filepath.Ext(w.filename)
	base := strings.TrimSuffix(w.filename, ext)
	archiveName := base + "_" + timestamp + ext + ".gz"

	// P1-16 防护（2026-10-13 审查）：压缩失败（含中途失败）绝不删除源文件。
	// 此前 compressLogFile 读取中途出错也返回 nil，生成截断 .gz 后源日志被删，
	// 这段日志永久丢失。现在：压缩失败保留源文件；成功才删除。
	if err := w.compressLogFile(w.filename, archiveName); err != nil {
		os.Stderr.WriteString("Log rotation: compress failed, keeping original file: " + err.Error() + "\n")
	} else {
		// Remove the original file after successful compression
		os.Remove(w.filename)
		// 清理超量历史归档，防止磁盘占满反噬 bbolt 写入
		w.pruneOldArchives(30)
	}

	// Open new file
	return w.openFile()
}

// compressLogFile compresses a log file using gzip.
// 所有错误路径（打开/写入/关闭 flush）都必须返回错误——中途失败时调用方
// 会保留源文件，截断的 .gz 也不会被误当作成功归档。
func (w *AsyncRotateWriter) compressLogFile(source, target string) error {
	// Open the source file
	// #nosec G304 -- source/target 由日志轮转器自身生成的文件路径，非外部输入
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()

	// Create the target gzip file
	// #nosec G304 -- 同上，轮转归档目标路径由轮转器生成
	dst, err := os.Create(target)
	if err != nil {
		return err
	}

	// Create a gzip writer
	gzw := gzip.NewWriter(dst)

	// Copy the source file to the gzip writer
	buf := make([]byte, 1024*1024) // 1MB buffer
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := gzw.Write(buf[:n]); werr != nil {
				gzw.Close()
				dst.Close()
				return werr
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				gzw.Close()
				dst.Close()
				return rerr
			}
			break
		}
	}

	// Close 错误必须检查：gzip 尾部/flush 失败 = 归档不完整
	if err := gzw.Close(); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return nil
}

// pruneOldArchives 清理超量的历史 .gz 归档（保留最新 maxKeep 份）。
// P1-16 防护：此前 .gz 无保留上限，logs/ 持续增长，磁盘占满反噬 bbolt 写入。
func (w *AsyncRotateWriter) pruneOldArchives(maxKeep int) {
	if maxKeep <= 0 {
		maxKeep = 30
	}
	ext := filepath.Ext(w.filename)
	base := strings.TrimSuffix(w.filename, ext)
	matches, err := filepath.Glob(base + "_*" + ext + ".gz")
	if err != nil || len(matches) <= maxKeep {
		return
	}
	sort.Strings(matches) // 文件名含时间戳，字典序即时间序
	for _, old := range matches[:len(matches)-maxKeep] {
		if err := os.Remove(old); err != nil {
			os.Stderr.WriteString("Log rotation: failed to prune old archive " + old + ": " + err.Error() + "\n")
		}
	}
}

// Write implements io.Writer (non-blocking, can drop)
func (w *AsyncRotateWriter) Write(p []byte) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	if w.closed {
		return 0, ErrWriterClosed
	}

	select {
	case w.ch <- append([]byte(nil), p...): // Copy to avoid race
	default:
		// Drop log if channel is full
		if n := w.dropCnt.Add(1); n%1000 == 0 {
			_, _ = os.Stderr.WriteString("Log dropped: " + strconv.FormatUint(n, 10) + "\n")
		}
	}
	return len(p), nil
}

// loop processes log messages in background
func (w *AsyncRotateWriter) loop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	defer close(w.done)

	buffer := make([][]byte, 0, 100)

	for {
		select {
		case p := <-w.ch:
			buffer = append(buffer, p)

			// Batch write when buffer is full
			if len(buffer) >= 50 {
				w.flush(buffer)
				buffer = buffer[:0]
			}

		case <-ticker.C:
			if len(buffer) > 0 {
				w.flush(buffer)
				buffer = buffer[:0]
			}

		case <-w.closeCh:
			// Close 已停止接收新日志，这里把队列里已接收的日志全部写入后再退出，
			// 否则尾部日志会随进程退出丢失
			for {
				select {
				case p := <-w.ch:
					buffer = append(buffer, p)
				default:
					if len(buffer) > 0 {
						w.flush(buffer)
					}
					return
				}
			}
		}
	}
}

// flush writes buffered logs to file
func (w *AsyncRotateWriter) flush(buf [][]byte) {
	for _, p := range buf {
		if w.size+int64(len(p)) > w.maxSize {
			w.rotate()
		}

		if w.file != nil {
			n, _ := w.file.Write(p)
			w.size += int64(n)
		}
	}
}

// Close stops accepting new logs, drains the queue and the internal batch, waits
// for the write goroutine to exit, and only then closes the file. It is safe to
// call more than once: later calls return the first call's result.
func (w *AsyncRotateWriter) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		close(w.closeCh)
		w.mu.Unlock()

		// 等写协程排空队列、写完最后一批日志后退出，再关文件
		<-w.done

		if w.file != nil {
			w.closeErr = w.file.Close()
			w.file = nil
		}
	})
	return w.closeErr
}

// Stats returns the number of dropped logs
func (w *AsyncRotateWriter) Stats() uint64 {
	return w.dropCnt.Load()
}

// InitLogger initializes the global logger
func InitLogger(logLevel string, logFile string, broadcaster *LogBroadcaster) (*zap.Logger, error) {
	// Parse log level
	level := zap.InfoLevel
	if logLevel != "" {
		if l, err := zapcore.ParseLevel(strings.ToLower(logLevel)); err == nil {
			level = l
		}
	}

	// 1. Console Encoder (Colorized)
	consoleEncoderConfig := zap.NewDevelopmentEncoderConfig()
	consoleEncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	consoleEncoder := zapcore.NewConsoleEncoder(consoleEncoderConfig)

	// 2. File Encoder (Standard text)
	fileEncoderConfig := zap.NewProductionEncoderConfig()
	fileEncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	fileEncoder := zapcore.NewConsoleEncoder(fileEncoderConfig)

	// 3. JSON Encoder for WebSocket (Easier to parse in frontend)
	jsonEncoderConfig := zap.NewProductionEncoderConfig()
	jsonEncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	jsonEncoder := zapcore.NewJSONEncoder(jsonEncoderConfig)

	cores := []zapcore.Core{}

	// Console Core
	cores = append(cores, zapcore.NewCore(
		consoleEncoder,
		zapcore.Lock(os.Stdout),
		level,
	))

	// File Core
	var fileWriter *AsyncRotateWriter
	if logFile != "" {
		// Create async rotate writer with 10MB max size and 1000 buffer
		fileWriter = NewAsyncRotateWriter(logFile, 10, 1000)
		cores = append(cores, zapcore.NewCore(
			fileEncoder,
			zapcore.AddSync(fileWriter),
			level,
		))
	}

	// Broadcaster Core (WebSocket)
	if broadcaster != nil {
		// Always allow Debug logs for WebSocket to support real-time monitoring
		// regardless of the file/console log level.
		cores = append(cores, zapcore.NewCore(
			jsonEncoder,
			zapcore.AddSync(broadcaster),
			zap.DebugLevel,
		))
	}

	// Combine all cores and enrich JSON logs with category/channel/device metadata.
	core := wrapMetadataCore(zapcore.NewTee(cores...))

	// Create logger
	logger := zap.New(core, zap.AddCaller())

	// Replace global logger
	zap.ReplaceGlobals(logger)
	zap.RedirectStdLog(logger)

	// 日志包持有文件写入器的生命周期：重新初始化时关闭上一代写入器，
	// 进程关停时由 Close 关闭当前写入器
	adoptWriter(logger, fileWriter)

	return logger, nil
}

// 全局日志写入器：InitLogger 换新时关闭旧写入器，Close 关停时关闭当前写入器，
// 避免后台协程与文件句柄泄漏。
var (
	globalMu     sync.Mutex
	globalWriter *AsyncRotateWriter
	globalLogger *zap.Logger
)

// adoptWriter hands the file writer to the package so its lifecycle follows the
// global logger: the previous writer, if any, is flushed and closed.
func adoptWriter(l *zap.Logger, w *AsyncRotateWriter) {
	globalMu.Lock()
	prev := globalWriter
	globalWriter = w
	globalLogger = l
	globalMu.Unlock()

	if prev == nil || prev == w {
		return
	}
	if err := prev.Close(); err != nil {
		_, _ = os.Stderr.WriteString("Logger: close previous writer: " + err.Error() + "\n")
	}
}

// Close flushes the global logger and shuts down the async file writer it owns.
// Call it at the end of graceful shutdown so logs still queued in the writer
// reach the file. It is safe to call more than once.
func Close() error {
	globalMu.Lock()
	writer := globalWriter
	lg := globalLogger
	globalWriter = nil
	globalMu.Unlock()

	if lg != nil {
		// zap 的 Sync 会把 core 里尚未落盘的内容写出；stdout 不是可同步设备时
		// 返回的 EINVAL 属正常情况，不影响文件日志
		_ = lg.Sync()
	}
	if writer == nil {
		return nil
	}
	return writer.Close()
}
