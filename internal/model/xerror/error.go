package xerror

import (
	"fmt"
)

type Error struct {
	Code int    `json:"code" example:"500"`
	Msg  string `json:"msg" example:"internal server error"`
}

type InternalServerErrorSample struct {
	Code int    `json:"code" example:"5000"`
	Msg  string `json:"msg" example:"internal server error"`
	Data string `json:"data" example:""`
}
type RequestParamsValidateErrorSample struct {
	Code int    `json:"code" example:"5100"`
	Msg  string `json:"msg" example:"request params validate error"`
	Data string `json:"data" example:""`
}

func (err *Error) Error() string {
	return fmt.Sprintf("code: %d, message: %s", err.Code, err.Msg)
}

// ErrorCodeInfo is the error code information
type ErrorCodeInfo struct {
	Code int    `json:"code" example:"5000"`
	Msg  string `json:"msg" example:"error message"`
	Name string `json:"name" example:"ErrorName"`
}

// GetAllErrorCodes gets the information of all error codes
// This function returns all defined error codes, no need to maintain a list by hand
func GetAllErrorCodes() []ErrorCodeInfo {
	// Build the map directly from the defined error code variables
	// When adding a new error code, just define it in the var block below and it is included here automatically
	errorVars := map[string]*Error{
		"Success":                  Success,
		"InternalServerError":      InternalServerError,
		"DatabaseError":            DatabaseError,
		"ValidationError":          ValidationError,
		"GroupNotFound":            GroupNotFound,
		"GroupAlreadyExists":       GroupAlreadyExists,
		"RequestParamsFormatError": RequestParamsFormatError,
	}

	result := make([]ErrorCodeInfo, 0, len(errorVars))
	for name, err := range errorVars {
		if err != nil {
			result = append(result, ErrorCodeInfo{
				Code: err.Code,
				Msg:  err.Msg,
				Name: name,
			})
		}
	}

	return result
}

var (
	Success = &Error{Code: 0, Msg: "success"}

	// Request errors (6400-6499) - invalid parameters
	RequestParamsError         = &Error{Code: 6400, Msg: "invalid request parameters"}
	ValidationError            = &Error{Code: 6401, Msg: "validation error"}
	RequestParamsFormatError   = &Error{Code: 6402, Msg: "request params format error"}
	RequestParamsValidateError = &Error{Code: 6403, Msg: "request params validate error"}
	MissingPubkeyError         = &Error{Code: 6404, Msg: "pubkey is required"}
	InvalidPathParamError      = &Error{Code: 6406, Msg: "invalid path parameter"}
	VersionMismatchError       = &Error{Code: 6407, Msg: "version mismatch"}
	QuerySessionExpiredError   = &Error{Code: 6408, Msg: "query session expired, please start over"}
	DecryptRequestFailed       = &Error{Code: 6409, Msg: "request decryption failed"}

	// System errors (6500-6599)
	CacheError          = &Error{Code: 6500, Msg: "cache error"}
	InternalServerError = &Error{Code: 6501, Msg: "internal server error"}
	DatabaseError       = &Error{Code: 6502, Msg: "database error"}
	DatabaseInsertError = &Error{Code: 6503, Msg: "database insert error"}
	DatabaseUpdateError = &Error{Code: 6504, Msg: "database update error"}
	DatabaseDeleteError = &Error{Code: 6505, Msg: "database delete error"}
	DatabaseQueryError  = &Error{Code: 6506, Msg: "database query error"}

	// Business errors (6600-6699)
	GroupNotFound            = &Error{Code: 6601, Msg: "group not found"}
	GroupAlreadyExists       = &Error{Code: 6602, Msg: "group already exists"}
	MemberNotFound           = &Error{Code: 6603, Msg: "member not found"}
	PermissionDenied         = &Error{Code: 6604, Msg: "permission denied"}
	InvalidOwner             = &Error{Code: 6605, Msg: "invalid owner"}
	NotGroupOwner            = &Error{Code: 6606, Msg: "only group owner can perform this operation"}
	JoinRequestNotFound      = &Error{Code: 6607, Msg: "join request not found"}
	JoinRequestListEmpty     = &Error{Code: 6608, Msg: "accept list and reject list cannot both be empty"}
	AcceptJoinRequestMissing = &Error{Code: 6609, Msg: "genPubkey, memberGenKeyList and metadata are required when accepting join requests"}
	JoinRequestExpired       = &Error{Code: 6610, Msg: "join request expired"}
	GroupMemberLimitExceeded = &Error{Code: 6611, Msg: "group member limit exceeded"}
	GroupAlreadyDisbanded    = &Error{Code: 6612, Msg: "group already disbanded"}

	// Group limit related errors (6613-6620)
	GroupMemberTooFew               = &Error{Code: 6613, Msg: "group member count too few"}
	GroupAdminLimitExceeded         = &Error{Code: 6614, Msg: "group admin limit exceeded"}
	UserGroupLimitExceeded          = &Error{Code: 6615, Msg: "user group limit exceeded"}
	UserOwnedGroupLimitExceeded     = &Error{Code: 6616, Msg: "user owned group limit exceeded"}
	UserAdminGroupLimitExceeded     = &Error{Code: 6617, Msg: "user admin group limit exceeded"}
	GroupNameTooLong                = &Error{Code: 6618, Msg: "group name too long"}
	GroupNoticeTooLong              = &Error{Code: 6619, Msg: "group notice too long"}
	GroupMemberAliasTooLong         = &Error{Code: 6620, Msg: "group member alias too long"}
	VersionMismatchWithData         = &Error{Code: 6621, Msg: "version mismatch"}
	OwnerTransferNotFound           = &Error{Code: 6622, Msg: "transfer request not found"}
	UserPendingRequestLimitExceeded = &Error{Code: 6623, Msg: "user pending request limit exceeded"}
	GroupPendingJoinLimitExceeded   = &Error{Code: 6624, Msg: "group pending join request limit exceeded"}
	BatchSizeLimitExceeded          = &Error{Code: 6625, Msg: "batch operation size limit exceeded"}
	GroupMemberCountMismatch        = &Error{Code: 6626, Msg: "group member count mismatch"}
	OwnerCannotBeAdmin              = &Error{Code: 6627, Msg: "owner cannot be set as admin"}
	GroupOwnerChangeDuplicateApply  = &Error{Code: 6628, Msg: "pending transfer request exists, please handle it first"}
	OwnerTransferInvalidated        = &Error{Code: 6629, Msg: "owner transfer invitation has been invalidated"}
	GenPubkeyDuplicate              = &Error{Code: 6630, Msg: "gen_pubkey already exists"}
	// NoReviewGroupDisabled: this deployment has disabled no-review groups (only returned when Basic.NoReviewJoinDisabled=true)
	NoReviewGroupDisabled = &Error{Code: 6631, Msg: "groups without join review are disabled, requireReview must be true"}
	// JoinRateLimitExceeded: one pubkey (or source IP) tried to join too many distinct groups within an hour
	JoinRateLimitExceeded = &Error{Code: 6633, Msg: "too many groups joined recently, please try again later"}
	// InviteRateLimitExceeded: invite rate above the limit (inviter / invitee of member/invite, or the sharer of member/join for no-review groups)
	InviteRateLimitExceeded = &Error{Code: 6634, Msg: "too many invitations recently, please try again later"}
	// GroupCreateRateLimitExceeded: one pubkey created more groups within an hour than allowed
	GroupCreateRateLimitExceeded = &Error{Code: 6635, Msg: "too many groups created recently, please try again later"}
)

// VersionMismatchWithDataError is the version mismatch error (carries the server versions)
type VersionMismatchWithDataError struct {
	Code int              `json:"code"`
	Msg  string           `json:"msg"`
	Data map[string]int64 `json:"data"`
}

func (e *VersionMismatchWithDataError) Error() string {
	return fmt.Sprintf("code: %d, message: %s, data: %+v", e.Code, e.Msg, e.Data)
}

// NewVersionMismatchWithDataError creates a version mismatch error carrying the mismatch versions
func NewVersionMismatchWithDataError(data map[string]int64) *VersionMismatchWithDataError {
	return &VersionMismatchWithDataError{
		Code: VersionMismatchWithData.Code,
		Msg:  VersionMismatchWithData.Msg,
		Data: data,
	}
}

// ========== Error helper functions ==========

// New creates a custom error
func New(code int, msg string) *Error {
	return &Error{Code: code, Msg: msg}
}

// NewWithField creates an error with a field name (used for parameter validation)
// The field information is integrated into the message, format: "fieldName: error message"
func NewWithField(code int, field string, msg string) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf("%s: %s", field, msg)}
}

// Newf creates an error with a formatted message
func Newf(code int, format string, args ...interface{}) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// NewfWithField creates an error with a field name and a formatted message
// The field information is integrated into the message, format: "fieldName: formatted message"
func NewfWithField(code int, field string, format string, args ...interface{}) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf("%s: %s", field, fmt.Sprintf(format, args...))}
}

// Wrap wraps an error and adds an error code
func Wrap(err error, code int, msg string) *Error {
	if err == nil {
		return nil
	}
	return &Error{
		Code: code,
		Msg:  fmt.Sprintf("%s: %v", msg, err),
	}
}

// WrapDatabase wraps a database error
func WrapDatabase(err error) *Error {
	if err == nil {
		return nil
	}
	return Wrap(err, DatabaseError.Code, DatabaseError.Msg)
}

// WrapValidation wraps a validation error
func WrapValidation(err error) *Error {
	if err == nil {
		return nil
	}
	return Wrap(err, ValidationError.Code, ValidationError.Msg)
}

// ========== Functions dedicated to parameter errors (6400-6499) ==========

// NewMissingPubkeyError creates a missing Pubkey error
func NewMissingPubkeyError(field string) *Error {
	return NewWithField(MissingPubkeyError.Code, field, MissingPubkeyError.Msg)
}

// NewInvalidPathParamError creates an invalid path parameter error
func NewInvalidPathParamError(param string) *Error {
	return NewfWithField(InvalidPathParamError.Code, param, "%s is required", param)
}

// NewVersionMismatchError creates a version number mismatch error
func NewVersionMismatchError(field string, expected, actual int64) *Error {
	return NewfWithField(
		VersionMismatchError.Code,
		field,
		"expected %d, but got %d",
		expected,
		actual,
	)
}

// ========== Internal cause of a server error ==========

// CausedError is a client-facing error together with the internal cause of the failure. The client gets Err (code and
// message) exactly as before; Error() is Err's text only, so the cause can never reach a response. The cause is kept
// for the single log line written where the request ends (errors.As / errors.Is see both Err and the cause).
type CausedError struct {
	Err   *Error
	cause error
}

func (e *CausedError) Error() string { return e.Err.Error() }

// Cause returns the internal cause (for logging only)
func (e *CausedError) Cause() error { return e.cause }

func (e *CausedError) Unwrap() []error { return []error{e.Err, e.cause} }

// WithCause returns e for the client and keeps cause for the log; a nil cause returns e itself.
func WithCause(e *Error, cause error) error {
	if cause == nil {
		return e
	}
	return &CausedError{Err: e, cause: cause}
}
