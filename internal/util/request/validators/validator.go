package validators

import (
	"regexp"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// ValidateRequired validates a required field
func ValidateRequired(fieldName string, value string) error {
	if value == "" {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s is required", fieldName)
	}
	return nil
}

// ValidateMaxLength validates the maximum length
func ValidateMaxLength(fieldName string, value string, maxLen int) error {
	if len(value) > maxLen {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s exceeds maximum length of %d", fieldName, maxLen)
	}
	return nil
}

// ValidateMinLength validates the minimum length
func ValidateMinLength(fieldName string, value string, minLen int) error {
	if len(value) < minLen {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s must be at least %d characters", fieldName, minLen)
	}
	return nil
}

// ValidatePubkey validates the public key format (64-character hex string)
func ValidatePubkey(fieldName string, pubkey string) error {
	if pubkey == "" {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s is required", fieldName)
	}

	// Validate that it is a 64-character hex string
	matched, err := regexp.MatchString("^[0-9a-fA-F]{64}$", pubkey)
	if err != nil {
		return xerror.WrapValidation(err)
	}

	if !matched {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s must be a 64-character hex string", fieldName)
	}

	return nil
}

// ValidateGroupID validates the group ID format
func ValidateGroupID(groupID string) error {
	if err := ValidateRequired("groupID", groupID); err != nil {
		return err
	}

	if err := ValidateMinLength("groupID", groupID, 1); err != nil {
		return err
	}

	if err := ValidateMaxLength("groupID", groupID, 255); err != nil {
		return err
	}

	return nil
}

// ValidateArrayNotEmpty validates that an array is not empty
func ValidateArrayNotEmpty(fieldName string, arr interface{}) error {
	switch v := arr.(type) {
	case []string:
		if len(v) == 0 {
			return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s cannot be empty", fieldName)
		}
	case []interface{}:
		if len(v) == 0 {
			return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s cannot be empty", fieldName)
		}
	default:
		return xerror.NewfWithField(xerror.RequestParamsError.Code, fieldName, "%s is invalid type", fieldName)
	}
	return nil
}

// CombineErrors combines several validation errors
func CombineErrors(errors ...error) error {
	var errMsgs []string
	for _, err := range errors {
		if err != nil {
			errMsgs = append(errMsgs, err.Error())
		}
	}

	if len(errMsgs) == 0 {
		return nil
	}

	if len(errMsgs) == 1 {
		return errors[0]
	}

	return xerror.Newf(xerror.ValidationError.Code, "validation failed: %v", errMsgs)
}
