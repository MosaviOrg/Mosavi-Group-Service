package apicontext

import (
	"context"
	"net/http"
	"strings"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type ApiContext struct {
	context.Context
	TraceId      string
	RootTraceId  string
	UserAgent    req.UserAgentInfo // information parsed from the User-Agent
	Pubkey       string            // user public key
	DeviceID     string            // device ID
	RawUserAgent string            // raw User-Agent string
	ClientIP     string            // gin's ClientIP() (behind the gateway this may be the address of the gateway or a load balancer)
}

// NewApiContext creates an ApiContext from an HTTP Request
// The Trace-Id header is preferred as TraceId and Root-Trace-Id as RootTraceId
// If they do not exist, a new UUID is generated
// It also parses the User-Agent and other common Headers
// Note: this function only reads or generates the TraceId from the request, it does not write the response headers automatically
// To pass the TraceId to the client, call WriteTraceIdsToResponse in the Handler
func NewApiContext(c *gin.Context) *ApiContext {
	r := c.Request
	if r == nil {
		// If there is no request, generate new trace IDs
		traceId := uuid.NewString()
		logger := log.WithTraceIds(traceId, traceId)
		logger.Debug("[ApiContext] TraceIds generated (no request)")
		return &ApiContext{
			Context:     context.Background(),
			TraceId:     traceId,
			RootTraceId: traceId,
		}
	}

	// Get the trace IDs from the headers
	traceId := r.Header.Get(constants.HeaderTraceID)
	rootTraceId := r.Header.Get(constants.HeaderRootTraceID)

	// Generate the missing trace IDs
	if traceId == "" && rootTraceId == "" {
		// Neither exists, generate new ones
		traceId = uuid.NewString()
		rootTraceId = traceId
		logger := log.WithTraceIds(traceId, rootTraceId)
		logger.Debugf("[ApiContext] TraceIds generated (no headers) - TraceId: %s, RootTraceId: %s", traceId, rootTraceId)
	} else if traceId != "" && rootTraceId == "" {
		// Only Trace-Id exists, use it as Root-Trace-Id
		rootTraceId = traceId
		logger := log.WithTraceIds(traceId, rootTraceId)
		logger.Debugf("[ApiContext] Root-Trace-Id set from Trace-Id - TraceId: %s, RootTraceId: %s", traceId, rootTraceId)
	} else if traceId == "" && rootTraceId != "" {
		// Only Root-Trace-Id exists, generate a new Trace-Id
		traceId = uuid.NewString()
		logger := log.WithTraceIds(traceId, rootTraceId)
		logger.Debugf("[ApiContext] Trace-Id generated, Root-Trace-Id from header - TraceId: %s, RootTraceId: %s", traceId, rootTraceId)
	} else {
		// Both exist
		logger := log.WithTraceIds(traceId, rootTraceId)
		logger.Debugf("[ApiContext] TraceIds from headers - TraceId: %s, RootTraceId: %s", traceId, rootTraceId)
	}

	// Get the User-Agent and parse it
	rawUserAgent := r.Header.Get(constants.HeaderUserAgent)
	userAgent := parseUserAgent(rawUserAgent)

	// Get the other common Headers
	pubkey := r.Header.Get(constants.HeaderPubkey)
	deviceID := r.Header.Get(constants.HeaderDeviceID)

	// Store the TraceId and RootTraceId in the gin.Context for later use in the response
	c.Header(constants.HeaderTraceID, traceId)
	c.Header(constants.HeaderRootTraceID, rootTraceId)

	return &ApiContext{
		Context:      r.Context(),
		TraceId:      traceId,
		RootTraceId:  rootTraceId,
		UserAgent:    userAgent,
		Pubkey:       pubkey,
		DeviceID:     deviceID,
		RawUserAgent: rawUserAgent,
		ClientIP:     c.ClientIP(),
	}
}

// New creates a new ApiContext, using the Background context and a newly generated UUID
func New() *ApiContext {
	traceId := uuid.NewString()
	return &ApiContext{
		Context:     context.Background(),
		TraceId:     traceId,
		RootTraceId: traceId,
	}
}

// Detach creates a copy of the ApiContext detached from the HTTP request lifecycle
// Replaces the original context with context.Background() and keeps the TraceId and other information
// Suitable for asynchronous goroutines that must keep running after the HTTP response has returned
func (ctx *ApiContext) Detach() *ApiContext {
	return &ApiContext{
		Context:     context.Background(),
		TraceId:     ctx.TraceId,
		RootTraceId: ctx.RootTraceId,
	}
}

// Trace creates a child ApiContext that keeps the RootTraceId and the parent TraceId and generates a new TraceId
func (ctx *ApiContext) Trace() *ApiContext {
	traceId, err := uuid.NewUUID()
	if err != nil {
		log.Warnf("[ApiContext] failed to generate a time-based trace id, using a random one: %v", log.SafeErr(err))
		traceId = uuid.New() // generate the UUID with the fallback method
	}
	return &ApiContext{
		Context:     ctx.Context,
		TraceId:     traceId.String(),
		RootTraceId: ctx.RootTraceId, // keep the RootTraceId
	}
}

// GetTraceId gets the current TraceId
func (ctx *ApiContext) GetTraceId() string {
	return ctx.TraceId
}

// GetRootTraceId gets the root-level TraceId
func (ctx *ApiContext) GetRootTraceId() string {
	return ctx.RootTraceId
}

// GetUserAgent gets the parsed User-Agent information
func (ctx *ApiContext) GetUserAgent() req.UserAgentInfo {
	return ctx.UserAgent
}

// GetPubkey gets the user public key
func (ctx *ApiContext) GetPubkey() string {
	return ctx.Pubkey
}

// GetDeviceID gets the device ID
func (ctx *ApiContext) GetDeviceID() string {
	return ctx.DeviceID
}

// GetRawUserAgent gets the raw User-Agent string
func (ctx *ApiContext) GetRawUserAgent() string {
	return ctx.RawUserAgent
}

// WriteTraceIdsToRequest writes the TraceId and RootTraceId into the request headers
// Used to pass these IDs when the gateway forwards the request to downstream servers
func (ctx *ApiContext) WriteTraceIdsToRequest(r *http.Request) {
	r.Header.Set(constants.HeaderTraceID, ctx.TraceId)
	r.Header.Set(constants.HeaderRootTraceID, ctx.RootTraceId)
}

// parseUserAgent parses the User-Agent string into structured information
// Example: Version/1.7.0 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2
func parseUserAgent(ua string) req.UserAgentInfo {
	result := req.UserAgentInfo{
		RawUserAgent: ua,
	}

	// Split each key/value pair by space
	parts := strings.Split(ua, constants.RequestUADelimiter)
	for _, part := range parts {
		if kv := strings.SplitN(part, constants.RequestUAKeyValueDelim, 2); len(kv) == 2 {
			key := strings.TrimSpace(kv[0])
			value := strings.TrimSpace(kv[1])

			// Set the corresponding field according to the key
			switch key {
			case constants.UAKeyVersion:
				result.Version = value
			case constants.UAKeyBuild:
				result.Build = value
			case constants.UAKeyOS:
				result.OS = value
			case constants.UAKeyOSVersion:
				result.OSVersion = value
			case constants.UAKeyDevice:
				result.Device = value
			case constants.UAKeyResolution:
				result.Resolution = value
			case constants.UAKeyEnv:
				result.Env = value
			case constants.UAKeyLanguage:
				result.Language = value
			case constants.UAKeyAppName:
				result.AppName = value
			case constants.UAKeyBuildConfig:
				result.BuildConfig = value
			case constants.UAKeyTimeZoneID:
				result.TimeZoneID = value
			case constants.UAKeyTimeZone:
				result.TimeZone = value
			}
		}
	}

	return result
}
