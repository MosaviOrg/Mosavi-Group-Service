package infra

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

func observeLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	t.Cleanup(restore)
	return logs
}

func TestGormLoggerTrace(t *testing.T) {
	sql := `SELECT * FROM "groups" WHERE group_id = $1`
	fc := func() (string, int64) { return sql, 1 }
	l := newGormLogger()

	tests := []struct {
		name      string
		elapsed   time.Duration
		err       error
		wantLines int
		want      []string
		notWant   []string
	}{
		{"fast statement", time.Millisecond, nil, 0, nil, nil},
		{"record not found", time.Millisecond, gorm.ErrRecordNotFound, 0, nil, nil},
		{"client went away", time.Millisecond, fmt.Errorf("query: %w", context.Canceled), 0, nil, nil},
		{"slow statement", 300 * time.Millisecond, nil, 1, []string{"slow statement", sql, "Rows: 1"}, nil},
		{"failed statement", time.Millisecond, errors.New("dial tcp 192.0.2.9:5432: i/o timeout"), 1,
			[]string{"statement failed", "i/o timeout", sql}, []string{"192.0.2.9"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := observeLogs(t)
			l.Trace(context.Background(), time.Now().Add(-tt.elapsed), fc, tt.err)
			entries := logs.AllUntimed()
			if len(entries) != tt.wantLines {
				t.Fatalf("want %d lines, got %d: %v", tt.wantLines, len(entries), entries)
			}
			for _, e := range entries {
				if e.Level != zapcore.WarnLevel {
					t.Errorf("level = %v, want warn", e.Level)
				}
				for _, w := range tt.want {
					if !strings.Contains(e.Message, w) {
						t.Errorf("%q does not contain %q", e.Message, w)
					}
				}
				for _, nw := range tt.notWant {
					if strings.Contains(e.Message, nw) {
						t.Errorf("%q must not contain %q", e.Message, nw)
					}
				}
			}
		})
	}
}

func TestGormLoggerSilentAndFilters(t *testing.T) {
	logs := observeLogs(t)
	silent := newGormLogger().LogMode(gormlogger.Silent)
	silent.Trace(context.Background(), time.Now().Add(-time.Second), func() (string, int64) { return "SELECT 1", 0 }, errors.New("boom"))
	if logs.Len() != 0 {
		t.Errorf("silent mode logged: %v", logs.AllUntimed())
	}

	l := newGormLogger()
	sql, vars := l.ParamsFilter(context.Background(), "UPDATE t SET a = $1", "secret-value")
	if sql != "UPDATE t SET a = $1" || vars != nil {
		t.Errorf("ParamsFilter must drop the values, got %q %v", sql, vars)
	}
	l.Warn(context.Background(), "cannot connect to %s", "postgres://u:pw"+"@"+"192.0.2.1:5432/db")
	if e := logs.AllUntimed(); len(e) != 1 || strings.Contains(e[0].Message, "pw@") || strings.Contains(e[0].Message, "192.0.2.1") {
		t.Errorf("Warn must scrub connection details: %v", e)
	}
}

func TestGormLoggerHelpers(t *testing.T) {
	if !fromShardingPlugin("gorm.io/sharding.ConnPool.ExecContext") || fromShardingPlugin("gorm.io/gorm.(*processor).Execute") {
		t.Error("fromShardingPlugin misclassifies callers")
	}
	if got := shortCaller("/build/src/internal/repo/group.go:50"); got != "internal/repo/group.go:50" {
		t.Errorf("shortCaller = %q", got)
	}
	long := "INSERT INTO t VALUES " + strings.Repeat("($1,$2), ", 100)
	if got := shortSQL(long); len(got) != gormMaxSQLLen+3 || !strings.HasSuffix(got, "...") {
		t.Errorf("shortSQL did not cut: %d", len(got))
	}
}
