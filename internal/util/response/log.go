package response

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap/zapcore"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

// LogLevelOf returns the level at which an error that ends a request is logged:
//
//   - request errors (64xx: invalid parameters, validation, decryption) and version mismatches (6621, the normal outcome
//     of optimistic locking): DEBUG
//   - business refusals (other 66xx: not found, not a member, permission, limits, rate limits): INFO
//   - context.Canceled (the client went away): DEBUG
//   - everything else (65xx and errors without a code, which reach the client as 6501): ERROR
func LogLevelOf(err error) zapcore.Level {
	var versionErr *xerror.VersionMismatchWithDataError
	if errors.As(err, &versionErr) {
		return zapcore.DebugLevel
	}
	var e *xerror.Error
	if errors.As(err, &e) {
		switch {
		case e.Code >= 6400 && e.Code < 6500, e.Code == xerror.VersionMismatchWithData.Code:
			return zapcore.DebugLevel
		case e.Code >= 6600 && e.Code < 6700:
			return zapcore.InfoLevel
		default:
			return zapcore.ErrorLevel
		}
	}
	if errors.Is(err, context.Canceled) {
		return zapcore.DebugLevel
	}
	return zapcore.ErrorLevel
}

// LogError logs err, the error that ends a request, once and at the level of its class (see LogLevelOf); the message is
// the formatted template followed by the error text and, for an xerror.CausedError, its internal cause; both have their
// connection details removed (log.SafeErr). Call it where the error is turned into the response, instead of logging
// the same error at every layer.
func LogError(logger *log.ContextLogger, err error, template string, args ...interface{}) {
	if err == nil {
		return
	}
	msg := template
	if len(args) > 0 {
		msg = fmt.Sprintf(template, args...)
	}
	text := log.SafeErr(err)
	var caused *xerror.CausedError
	if errors.As(err, &caused) {
		text += " (cause: " + log.SafeErr(caused.Cause()) + ")"
	}
	logger.AddCallerSkip(1).Logf(LogLevelOf(err), "%s: %s", msg, text)
}
