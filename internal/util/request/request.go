package request

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	config "github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	modelReq "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

var (
	validate      *validator.Validate
	validatorOnce sync.Once
)

func getValidator() *validator.Validate {
	validatorOnce.Do(func() {
		validate = validator.New()

		// Register the custom validation rules
		registerCustomValidations(validate)
	})
	return validate
}

// registerCustomValidations registers all custom validation rules
func registerCustomValidations(v *validator.Validate) {
	// Register the validation rules related to requireReview
	_ = v.RegisterValidation("require_key_when_no_review", validateRequireKeyWhenNoReview)
	_ = v.RegisterValidation("no_key_when_review", validateNoKeyWhenReview)
}

// validateRequireKeyWhenNoReview validates: when requireReview is false, encryptedGenkeyWithClientKey must have a value
func validateRequireKeyWhenNoReview(fl validator.FieldLevel) bool {
	// Get the current field value (encryptedGenkeyWithClientKey)
	fieldValue := fl.Field().String()

	// Get the parent struct (Metadata)
	parent := fl.Parent()

	// Get the requireReview field
	requireReviewField := parent.FieldByName("RequireReview")
	if !requireReviewField.IsValid() {
		return true // if the field cannot be found, skip the validation
	}

	requireReview := requireReviewField.Bool()

	// If requireReview is false, encryptedGenkeyWithClientKey must have a value
	if !requireReview && fieldValue == "" {
		return false
	}

	return true
}

// validateNoKeyWhenReview validates: when requireReview is true, encryptedGenkeyWithClientKey must not have a value
func validateNoKeyWhenReview(fl validator.FieldLevel) bool {
	// Get the current field value (encryptedGenkeyWithClientKey)
	fieldValue := fl.Field().String()

	// Get the parent struct (Metadata)
	parent := fl.Parent()

	// Get the requireReview field
	requireReviewField := parent.FieldByName("RequireReview")
	if !requireReviewField.IsValid() {
		return true // if the field cannot be found, skip the validation
	}

	requireReview := requireReviewField.Bool()

	// If requireReview is true, encryptedGenkeyWithClientKey must not have a value
	if requireReview && fieldValue != "" {
		return false
	}

	return true
}

func BodyParse[R any](ctx *gin.Context) (req R, err error) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)

	// Parse the Body
	if err = ctx.ShouldBind(&req); err != nil {
		logValidationError(apiCtx, constants.RequestParseTypeBody, constants.RequestErrorTypeParseFailed,
			ctx.Request.Method, ctx.Request.URL.Path, "", err)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return req, BodyTooLargeError(tooLarge.Limit)
		}
		errMsg := formatValidationError(err)
		return req, &xerror.Error{Code: xerror.RequestParamsFormatError.Code, Msg: errMsg}
	}

	// Validate the parameters (including the custom validation rules)
	if err = getValidator().Struct(&req); err != nil {
		errMsg := formatValidationError(err)
		logValidationError(apiCtx, constants.RequestParseTypeBody, constants.RequestErrorTypeValidateFailed,
			ctx.Request.Method, ctx.Request.URL.Path, "", err)
		return req, &xerror.Error{Code: xerror.RequestParamsValidateError.Code, Msg: errMsg}
	}

	// Length limits of client-controlled lists, before the handler does any work
	if limiter, ok := any(req).(modelReq.ListLimiter); ok {
		basic := config.EnvConfig.Basic
		limits := modelReq.ListLimits{SyncGroupList: basic.GetMaxSyncGroupListItems(), UpgradeGroupList: basic.GetMaxUpgradeGroupListItems()}
		if err = limiter.CheckListLimits(limits); err != nil {
			logValidationError(apiCtx, constants.RequestParseTypeBody, constants.RequestErrorTypeValidateFailed,
				ctx.Request.Method, ctx.Request.URL.Path, "", err)
			return req, err
		}
	}

	return
}

// BodyTooLargeError is the answer to a request body above Basic.MaxRequestBodyBytes (6400)
func BodyTooLargeError(limit int64) *xerror.Error {
	return xerror.Newf(xerror.RequestParamsError.Code, "request body too large (max %d bytes)", limit)
}

func QueryParse[R any](ctx *gin.Context) (req R, err error) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)

	// Parse the Query
	if err = ctx.ShouldBindQuery(&req); err != nil {
		errMsg := formatValidationError(err)
		logValidationError(apiCtx, constants.RequestParseTypeQuery, constants.RequestErrorTypeParseFailed,
			ctx.Request.Method, ctx.Request.URL.Path, ctx.Request.URL.RawQuery, err)
		return req, &xerror.Error{Code: xerror.RequestParamsFormatError.Code, Msg: errMsg}
	}

	// Validate the parameters
	if err = getValidator().Struct(&req); err != nil {
		errMsg := formatValidationError(err)
		logValidationError(apiCtx, constants.RequestParseTypeQuery, constants.RequestErrorTypeValidateFailed,
			ctx.Request.Method, ctx.Request.URL.Path, ctx.Request.URL.RawQuery, err)
		return req, &xerror.Error{Code: xerror.RequestParamsValidateError.Code, Msg: errMsg}
	}
	return
}

func PathParamsParser[R any](c *gin.Context) (req R, err error) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(c)

	// Parse the Path parameters
	reqType := reflect.TypeOf(req)
	reqValue := reflect.ValueOf(&req).Elem()

	// Check whether it is a struct type
	if reqType.Kind() != reflect.Struct {
		logValidationError(apiCtx, constants.RequestParseTypePath, constants.RequestErrorTypeParseFailed,
			c.Request.Method, c.Request.URL.Path, "",
			fmt.Errorf("%s %s", constants.RequestParseTypePath, constants.RequestErrorNonStructType))
		return req, xerror.RequestParamsFormatError
	}

	for i := 0; i < reqType.NumField(); i++ {
		fieldName := reqType.Field(i).Tag.Get(constants.RequestTagParam)
		if fieldName == "" {
			continue // skip fields without a param tag
		}
		fieldValue := c.Param(fieldName)
		reqValue.Field(i).SetString(fieldValue)
	}

	// Validate the parameters
	if err = getValidator().Struct(req); err != nil {
		errMsg := formatValidationError(err)
		logValidationError(apiCtx, constants.RequestParseTypePath, constants.RequestErrorTypeValidateFailed,
			c.Request.Method, c.Request.URL.Path, "", err)
		return req, &xerror.Error{Code: xerror.RequestParamsValidateError.Code, Msg: errMsg}
	}

	return req, nil
}

// formatValidationError formats a validation error into a user-friendly message
func formatValidationError(err error) string {
	var validationErrors validator.ValidationErrors
	if errors.As(err, &validationErrors) {
		// Only return the details of the first error field
		if len(validationErrors) > 0 {
			fieldErr := validationErrors[0]
			field := fieldErr.Field()
			tag := fieldErr.Tag()

			// Return a friendly error message according to the different validation tags
			switch tag {
			case "required":
				return fmt.Sprintf("%s is required", field)
			case "min":
				return fmt.Sprintf("%s must be at least %s", field, fieldErr.Param())
			case "max":
				return fmt.Sprintf("%s must be at most %s", field, fieldErr.Param())
			case "email":
				return fmt.Sprintf("%s must be a valid email", field)
			case "oneof":
				return fmt.Sprintf("%s must be one of: %s", field, fieldErr.Param())
			case "require_key_when_no_review":
				return "encryptedGenkeyWithClientKey is required when requireReview is false"
			case "no_key_when_review":
				return "encryptedGenkeyWithClientKey must be empty when requireReview is true"
			default:
				return fmt.Sprintf("%s validation failed (%s)", field, tag)
			}
		}
	}
	// If it is not a validation error, return the original error message
	return err.Error()
}

// logValidationError handles the log output of validation errors in one place
func logValidationError(apiCtx *apicontext.ApiContext, parseType, errorType, method, path, query string, err error) {
	// Defensive programming: check whether apiCtx is nil
	if apiCtx == nil {
		log.Debugf("[Request] %s %s - Method: %s, Path: %s, Error: %s",
			parseType, errorType, method, path, constants.RequestErrorAPIContextNil)
		return
	}

	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	var validationErrors validator.ValidationErrors
	if errors.As(err, &validationErrors) {
		// Format the validation error field
		var errDetails []string
		for _, fieldErr := range validationErrors {
			detail := fieldErr.Field() + "(" + fieldErr.Tag()
			if fieldErr.Param() != "" {
				detail += "=" + fieldErr.Param()
			}
			detail += ")"
			errDetails = append(errDetails, detail)
		}

		// Decide the log format by whether there are query parameters
		if query != "" {
			logger.Debugf("[Request] %s %s - Method: %s, Path: %s, HasQuery: true, InvalidFields: %v",
				parseType, errorType, method, path, errDetails)
		} else {
			logger.Debugf("[Request] %s %s - Method: %s, Path: %s, InvalidFields: %v",
				parseType, errorType, method, path, errDetails)
		}
	} else {
		// Not a validation error, print the complete error information
		if query != "" {
			logger.Debugf("[Request] %s %s - Method: %s, Path: %s, HasQuery: true, Error: %v",
				parseType, errorType, method, path, log.SafeErr(err))
		} else {
			logger.Debugf("[Request] %s %s - Method: %s, Path: %s, Error: %v",
				parseType, errorType, method, path, log.SafeErr(err))
		}
	}
}

// MossApiReqHeaderParse generates the request headers from the parameters
func MossApiReqHeaderParse(env config.Env, method, path, userAgent string, data map[string]interface{}) (map[string]string, error) {
	timeStampUrl := fmt.Sprintf("%s%s", env.Basic.MossGatewayBaseUrl, env.Basic.MossApiTimeStampPath)
	timestamp, err := getTimeStamp(timeStampUrl, env.Basic.MossApiRequestPubkey)
	if err != nil {
		return nil, fmt.Errorf("failed to get timestamp: %v", err)
	}
	dataStr, err := jsonStringify(sortObjectKeys(data))
	if err != nil {
		return nil, fmt.Errorf("failed to stringify data: %v", err)
	}

	reqHeaders := map[string]string{
		"Pubkey":     env.Basic.MossApiRequestPubkey,
		"Timestamp":  timestamp,
		"User-Agent": userAgent,
	}
	if userAgent == "" {
		delete(reqHeaders, "User-Agent")
	}

	sortedData := map[string]string{
		"Method": method,
		"Path":   path,
		"Data":   dataStr,
	}
	for key, value := range sortedData {
		reqHeaders[key] = value
	}

	// Generate the signature parameters
	signParams := genSignParamsMD5(reqHeaders, env.Basic.MossApiRequestToken)

	// Generate the signature with the token and prikey
	sign, err := signMessage(signParams, env.Basic.MossApiRequestPrikey)
	if err != nil {
		return nil, fmt.Errorf("failed to sign message: %v", err)
	}

	// Add the signature to the headers
	headers := map[string]string{
		"Pubkey":    env.Basic.MossApiRequestPubkey,
		"Sign":      sign,
		"Timestamp": timestamp,
	}

	return headers, nil
}

// sortObjectKeys sorts the keys of an object
func sortObjectKeys(data map[string]interface{}) map[string]interface{} {
	sortedData := make(map[string]interface{})
	keys := make([]string, 0, len(data))

	// Get the keys and sort them
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// Build a new sorted object for each key
	for _, key := range keys {
		sortedData[key] = data[key]
	}
	return sortedData
}

// getTimeStamp gets the timestamp
func getTimeStamp(url, pubkey string) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %v", err)
	}

	// Set the request headers
	req.Header.Set("pubkey", pubkey)
	req.Header.Set("Content-Type", "application/json")

	// Send the request
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %v", err)
	}
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil {
			log.Debugf("[Request] failed to close the timestamp response body: %v", log.SafeErr(err))
		}
	}(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("expected status 200, got: %d", resp.StatusCode)
	}

	// Parse the response data
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %v", err)
	}

	var responseData res.TimeStampResp
	if err := json.Unmarshal(body, &responseData); err != nil {
		return "", fmt.Errorf("failed to unmarshal response: %v", err)
	}

	// Extract the timestamp
	timestamp := responseData.Data.Timestamp

	return strconv.FormatInt(timestamp, 10), nil
}

// jsonStringify serializes any Go value into a JSON string
func jsonStringify(v interface{}) (string, error) {
	bytes, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(bytes), nil
}

// genSignParamsMD5 generates the md5 value from the parameter object and the API key
func genSignParamsMD5(obj map[string]string, apiKey string) string {
	// Sort the keys of the map
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// Build the query string
	var queryString strings.Builder
	for _, key := range keys {
		queryString.WriteString(fmt.Sprintf("%s=%v&", key, obj[key]))
	}

	// Append the API key
	queryString.WriteString(fmt.Sprintf("Token=%s", apiKey))

	// Generate the MD5 hash
	hash := md5.Sum([]byte(queryString.String()))
	return hex.EncodeToString(hash[:])
}

// signMessage signs the message with the private key
func signMessage(message string, privateKey string) (string, error) {
	// Convert the private key from a hex string to a byte array
	privateKeyBytes, err := hex.DecodeString(privateKey)
	if err != nil {
		return "", err
	}
	// Generate the private key object from the private key byte array
	privKey, _ := btcec.PrivKeyFromBytes(privateKeyBytes)

	// Convert the message to a byte array and compute the SHA-256 hash
	messageBytes := []byte(message)
	hash := sha256.Sum256(messageBytes)

	// Sign the hash with the Schnorr signature algorithm
	signature, err := schnorr.Sign(privKey, hash[:])
	if err != nil {
		return "", err
	}

	// Serialize the signature to a byte array and convert it to a hex string
	signatureBytes := signature.Serialize()
	signatureHex := hex.EncodeToString(signatureBytes)

	return signatureHex, nil
}
