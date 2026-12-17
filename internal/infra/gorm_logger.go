package infra

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/gorm/utils"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

const (
	// gormSlowThreshold: statements that take longer are logged at WARN
	gormSlowThreshold = 200 * time.Millisecond
	// gormMaxSQLLen: longer statements (batch inserts) are cut in the log line
	gormMaxSQLLen = 300
)

// gormLogger writes GORM's slow-statement and error lines to the service logger at WARN. Statements are logged with
// their placeholders, never with the parameter values (ParamsFilter), and errors without connection details
// (log.SafeErr). gorm.ErrRecordNotFound and context.Canceled are not logged: the caller handles them.
type gormLogger struct {
	level         gormlogger.LogLevel
	slowThreshold time.Duration
}

func newGormLogger() *gormLogger {
	return &gormLogger{level: gormlogger.Warn, slowThreshold: gormSlowThreshold}
}

// LogMode implements gormlogger.Interface
func (l *gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	n := *l
	n.level = level
	return &n
}

// Info implements gormlogger.Interface
func (l *gormLogger) Info(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Info {
		log.Debugf("[gorm] %s", log.Scrub(fmt.Sprintf(msg, data...)))
	}
}

// Warn implements gormlogger.Interface
func (l *gormLogger) Warn(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Warn {
		log.Warnf("[gorm] %s", log.Scrub(fmt.Sprintf(msg, data...)))
	}
}

// Error implements gormlogger.Interface; GORM returns the same error to the caller, which logs it where it is handled.
func (l *gormLogger) Error(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Error {
		log.Warnf("[gorm] %s", log.Scrub(fmt.Sprintf(msg, data...)))
	}
}

// ParamsFilter implements gorm.ParamsFilter: the logged statement keeps its placeholders ($1, $2, ...) and no values.
func (l *gormLogger) ParamsFilter(_ context.Context, sql string, _ ...interface{}) (string, []interface{}) {
	return sql, nil
}

// Trace implements gormlogger.Interface
func (l *gormLogger) Trace(_ context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= gormlogger.Silent {
		return
	}
	// The sharding plugin traces the statements of the sharded tables a second time, with the parameter values filled
	// in; GORM has already traced the same statement through ParamsFilter.
	if pc, _, _, ok := runtime.Caller(1); ok {
		if f := runtime.FuncForPC(pc); f != nil && fromShardingPlugin(f.Name()) {
			return
		}
	}
	elapsed := time.Since(begin)
	switch {
	case err != nil && l.level >= gormlogger.Error:
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, context.Canceled) {
			return
		}
		sql, rows := fc()
		log.Warnf("[gorm] statement failed: %s, Elapsed: %s, Rows: %d, Caller: %s, SQL: %s",
			log.SafeErr(err), elapsed, rows, shortCaller(utils.FileWithLineNum()), shortSQL(sql))
	case l.slowThreshold > 0 && elapsed > l.slowThreshold && l.level >= gormlogger.Warn:
		sql, rows := fc()
		log.Warnf("[gorm] slow statement, Elapsed: %s, Threshold: %s, Rows: %d, Caller: %s, SQL: %s",
			elapsed, l.slowThreshold, rows, shortCaller(utils.FileWithLineNum()), shortSQL(sql))
	}
}

// fromShardingPlugin reports whether funcName (the caller of Trace) belongs to the gorm.io/sharding plugin
func fromShardingPlugin(funcName string) bool {
	return strings.HasPrefix(funcName, "gorm.io/sharding.")
}

// shortCaller keeps the path from internal/ on (no build directory)
func shortCaller(file string) string {
	if i := strings.LastIndex(file, "/internal/"); i >= 0 {
		return file[i+1:]
	}
	return file
}

func shortSQL(sql string) string {
	sql = strings.Join(strings.Fields(sql), " ")
	if len(sql) > gormMaxSQLLen {
		return sql[:gormMaxSQLLen] + "..."
	}
	return sql
}
