package logger_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/logger"
	"gorm.io/gorm"
	dlog "gorm.io/gorm/logger"
)

func TestDBLoggerInfoFormatsPrintfArgs(t *testing.T) {
	dir := t.TempDir()
	fileName := "db_logger_printf.log"
	glog := logger.Newglog(dir, fileName, "db_logger_printf.log.err", &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       false,
		Colorful:     false,
		Loglevel:     logger.DEBUG,
		CtxValueKey:  "trace_id",
	})
	dbLogger := logger.New(glog, dlog.Config{
		SlowThreshold:             time.Second,
		LogLevel:                  dlog.Info,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})

	dbLogger.Info(context.Background(), "db logger id=%d name=%s", 7, "alice")

	line := readLastLogLine(t, filepath.Join(dir, fileName))
	if strings.Contains(line, "!BADKEY") {
		t.Fatalf("db logger printf args should not be written as slog attrs: %q", line)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(line), &fields); err != nil {
		t.Fatalf("db logger line should be json, got %q: %v", line, err)
	}
	if fields["msg"] != "db logger id=7 name=alice" {
		t.Fatalf("msg = %v", fields["msg"])
	}
	if fields["source_db"] == "" {
		t.Fatalf("source_db should be set: %q", line)
	}
}

func TestDBLoggerInfoKeepsStructuredAttrs(t *testing.T) {
	dir := t.TempDir()
	fileName := "db_logger_attrs.log"
	glog := logger.Newglog(dir, fileName, "db_logger_attrs.log.err", &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       false,
		Colorful:     false,
		Loglevel:     logger.DEBUG,
		CtxValueKey:  "trace_id",
	})
	dbLogger := logger.New(glog, dlog.Config{
		SlowThreshold:             time.Second,
		LogLevel:                  dlog.Info,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})

	dbLogger.Info(context.Background(), "db logger attrs", "db1", 1, "db2", 2)

	line := readLastLogLine(t, filepath.Join(dir, fileName))
	var fields map[string]any
	if err := json.Unmarshal([]byte(line), &fields); err != nil {
		t.Fatalf("db logger line should be json, got %q: %v", line, err)
	}
	if fields["msg"] != "db logger attrs" {
		t.Fatalf("msg = %v", fields["msg"])
	}
	if fields["db1"] != float64(1) || fields["db2"] != float64(2) {
		t.Fatalf("structured attrs not written correctly: %q", line)
	}
}

func TestDBLoggerTraceWithSourceUsesSlowThreshold(t *testing.T) {
	dir := t.TempDir()
	fileName := "db_logger_slow.log"
	glog := logger.Newglog(dir, fileName, "db_logger_slow.log.err", &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       false,
		Colorful:     false,
		Loglevel:     logger.WARN,
		CtxValueKey:  "trace_id",
	})
	dbLogger := logger.New(glog, dlog.Config{
		SlowThreshold:             time.Millisecond,
		LogLevel:                  dlog.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})

	traceLogger, ok := dbLogger.(interface {
		TraceWithSource(context.Context, time.Time, func() (string, int64), error, string)
	})
	if !ok {
		t.Fatal("database logger does not expose TraceWithSource")
	}
	traceLogger.TraceWithSource(context.Background(), time.Now().Add(-20*time.Millisecond), func() (string, int64) {
		return "SELECT `id` FROM `users` WHERE `id` = ?", 1
	}, nil, "execution_test.go:123")

	line := readLastLogLine(t, filepath.Join(dir, fileName))
	var fields map[string]any
	if err := json.Unmarshal([]byte(line), &fields); err != nil {
		t.Fatalf("slow SQL log should be json, got %q: %v", line, err)
	}
	if fields["msg"] != "SQLSLOWLOG" {
		t.Fatalf("msg = %v, want SQLSLOWLOG", fields["msg"])
	}
	if fields["slowlog"] != "SLOW SQL >= 1ms" {
		t.Fatalf("slowlog = %v", fields["slowlog"])
	}
	if fields["sql"] != "SELECT `id` FROM `users` WHERE `id` = ?" || fields["rows"] != float64(1) {
		t.Fatalf("slow SQL fields = %q", line)
	}
	if fields["source_db"] != "execution_test.go:123" {
		t.Fatalf("source_db = %v", fields["source_db"])
	}
}

func TestDBLoggerIgnoresGORMAndSQLNoRows(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "gorm", err: gorm.ErrRecordNotFound},
		{name: "database_sql", err: sql.ErrNoRows},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fileName := "db_logger_not_found.log"
			glog := logger.Newglog(dir, fileName, "db_logger_not_found.log.err", &logger.Glogconf{
				RotateMethod: logger.ROTATE_FILE_DAILY,
				Stdout:       false,
				Colorful:     false,
				Loglevel:     logger.ERROR,
				CtxValueKey:  "trace_id",
			})
			dbLogger := logger.New(glog, dlog.Config{
				SlowThreshold:             time.Second,
				LogLevel:                  dlog.Error,
				IgnoreRecordNotFoundError: true,
				Colorful:                  false,
			})
			traceLogger, ok := dbLogger.(interface {
				TraceWithSource(context.Context, time.Time, func() (string, int64), error, string)
			})
			if !ok {
				t.Fatal("database logger does not expose TraceWithSource")
			}

			traceLogger.TraceWithSource(context.Background(), time.Now(), func() (string, int64) {
				return "SELECT id FROM users WHERE id = ?", 0
			}, tt.err, "not_found_test.go:1")

			data, err := os.ReadFile(filepath.Join(dir, fileName))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(data)) != "" {
				t.Fatalf("record-not-found error should be ignored, got %q", string(data))
			}
		})
	}
}
