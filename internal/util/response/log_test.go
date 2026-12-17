package response

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

func TestLogLevelOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want zapcore.Level
	}{
		{"request params", xerror.RequestParamsError, zapcore.DebugLevel},
		{"decrypt failed", xerror.DecryptRequestFailed, zapcore.DebugLevel},
		{"field error", xerror.NewWithField(xerror.RequestParamsError.Code, "applyId", "bad"), zapcore.DebugLevel},
		{"version mismatch with data", xerror.NewVersionMismatchWithDataError(map[string]int64{"memberVer": 2}), zapcore.DebugLevel},
		{"version mismatch code", xerror.VersionMismatchWithData, zapcore.DebugLevel},
		{"permission denied", xerror.PermissionDenied, zapcore.InfoLevel},
		{"rate limited", xerror.JoinRateLimitExceeded, zapcore.InfoLevel},
		{"group not found wrapped", fmt.Errorf("tx: %w", xerror.GroupNotFound), zapcore.InfoLevel},
		{"database error", xerror.WrapDatabase(errors.New("deadlock")), zapcore.ErrorLevel},
		{"internal error", xerror.InternalServerError, zapcore.ErrorLevel},
		{"plain error", errors.New("connection reset"), zapcore.ErrorLevel},
		{"client went away", fmt.Errorf("query: %w", context.Canceled), zapcore.DebugLevel},
		{"timeout stays an error", context.DeadlineExceeded, zapcore.ErrorLevel},
		{"server error with cause", xerror.WithCause(xerror.CacheError, errors.New("redis down")), zapcore.ErrorLevel},
		{"business error with cause", xerror.WithCause(xerror.PermissionDenied, errors.New("not admin")), zapcore.InfoLevel},
	}
	for _, tt := range tests {
		if got := LogLevelOf(tt.err); got != tt.want {
			t.Errorf("%s: LogLevelOf() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestLogError(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()
	logger := log.WithTraceIds("t1", "r1")

	LogError(logger, nil, "never logged")
	LogError(logger, xerror.PermissionDenied, "%s RemoveMember - failed, GroupID: %s", "[Controller]", "g1")
	LogError(logger, errors.New("dial tcp 192.0.2.7:5432: connect: connection refused"), "CreateGroup - failed")
	LogError(logger, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("query group: %w", errors.New("deadlock detected"))), "SyncGroupByVersion - failed")

	entries := logs.AllUntimed()
	if len(entries) != 3 {
		t.Fatalf("want 3 entries, got %d", len(entries))
	}
	if e := entries[2]; e.Level != zapcore.ErrorLevel ||
		e.Message != "SyncGroupByVersion - failed: code: 6501, message: internal server error (cause: query group: deadlock detected)" {
		t.Errorf("unexpected caused entry: %v %q", e.Level, e.Message)
	}
	if e := entries[0]; e.Level != zapcore.InfoLevel ||
		e.Message != "[Controller] RemoveMember - failed, GroupID: g1: code: 6604, message: permission denied" {
		t.Errorf("unexpected business entry: %v %q", e.Level, e.Message)
	}
	e := entries[1]
	if e.Level != zapcore.ErrorLevel || strings.Contains(e.Message, "192.0.2.7") || !strings.Contains(e.Message, "connection refused") {
		t.Errorf("unexpected server entry: %v %q", e.Level, e.Message)
	}
	if !strings.HasSuffix(e.Caller.File, "response/log_test.go") {
		t.Errorf("caller should be the code that called LogError, got %s", e.Caller.File)
	}
	if e.ContextMap()["trace.id"] != "t1" {
		t.Errorf("trace id missing: %v", e.ContextMap())
	}
}
