package logger

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
)

// newTestWriter 创建写入 t.TempDir() 下的异步轮转写入器
func newTestWriter(t *testing.T, buffer int) (*AsyncRotateWriter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "logs", "test.log")
	w := NewAsyncRotateWriter(path, 10, buffer)
	t.Cleanup(func() { _ = w.Close() })
	return w, path
}

// Close 返回后，关闭前被接收的日志必须已经全部写入文件
func TestAsyncRotateWriterCloseFlushesAcceptedLogs(t *testing.T) {
	w, path := newTestWriter(t, 1000)

	const lines = 300
	for i := 0; i < lines; i++ {
		if _, err := w.Write([]byte(fmt.Sprintf("line-%03d\n", i))); err != nil {
			t.Fatalf("Write(%d): %v", i, err)
		}
	}
	if got := w.Stats(); got != 0 {
		t.Fatalf("dropped %d logs before close, want 0", got)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	for i := 0; i < lines; i++ {
		want := fmt.Sprintf("line-%03d\n", i)
		if !strings.Contains(string(data), want) {
			t.Fatalf("log file is missing %q after Close (%d bytes written)", want, len(data))
		}
	}
}

// 重复 Close 不得 panic，且返回首次 Close 的结果
func TestAsyncRotateWriterCloseIsIdempotent(t *testing.T) {
	w, _ := newTestWriter(t, 1000)

	if _, err := w.Write([]byte("before-close\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// 关闭后的 Write 必须报错，而不是静默丢弃
func TestAsyncRotateWriterWriteAfterCloseFails(t *testing.T) {
	w, _ := newTestWriter(t, 1000)

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := w.Write([]byte("after-close\n")); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("Write after Close returned %v, want ErrWriterClosed", err)
	}
}

// 并发写入下 Close 仍须排空所有已接收日志
func TestAsyncRotateWriterCloseDrainsConcurrentWrites(t *testing.T) {
	w, path := newTestWriter(t, 1000)

	const writers, perWriter = 4, 50
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	for g := 0; g < writers; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				if _, err := w.Write([]byte(fmt.Sprintf("w%d-%03d\n", g, i))); err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Write: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := w.Stats(); got != 0 {
		t.Fatalf("dropped %d logs, want 0", got)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	for g := 0; g < writers; g++ {
		for i := 0; i < perWriter; i++ {
			want := fmt.Sprintf("w%d-%03d\n", g, i)
			if !strings.Contains(string(data), want) {
				t.Fatalf("log file is missing %q after Close", want)
			}
		}
	}
}

// 重新初始化 logger 时必须关闭上一代写入器，否则旧文件里的日志丢失、协程泄漏
func TestInitLoggerClosesPreviousWriter(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.log")
	second := filepath.Join(dir, "second.log")

	if _, err := InitLogger("info", first, nil); err != nil {
		t.Fatalf("InitLogger(first): %v", err)
	}
	t.Cleanup(func() { _ = Close() })

	zap.L().Info("first-logger-line")

	if _, err := InitLogger("info", second, nil); err != nil {
		t.Fatalf("InitLogger(second): %v", err)
	}
	zap.L().Info("second-logger-line")

	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	firstData, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read first log file: %v", err)
	}
	if !strings.Contains(string(firstData), "first-logger-line") {
		t.Fatalf("first log file lost the line logged before re-init: %q", string(firstData))
	}

	secondData, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read second log file: %v", err)
	}
	if !strings.Contains(string(secondData), "second-logger-line") {
		t.Fatalf("second log file lost the line logged before Close: %q", string(secondData))
	}
}
