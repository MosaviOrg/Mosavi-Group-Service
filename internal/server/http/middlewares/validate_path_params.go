package middlewares

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
	"github.com/gin-gonic/gin"
)

// ValidatePathParams returns a middleware that validates the given path parameters
// Used to declaratively validate that the path parameters in a route exist
// Example: ValidatePathParams(constants.ParamGroupID) validates that the group_id parameter exists
func ValidatePathParams(requiredParams ...string) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		// Create the API context
		apiCtx := apicontext.NewApiContext(ctx)
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// Validate each required path parameter
		for _, param := range requiredParams {
			value := ctx.Param(param)
			if value == "" {
				logger.Debugf("%s ValidatePathParams - path parameter missing: %s, Path: %s",
					constants.LogPrefixMiddleware, param, ctx.Request.URL.Path)
				response.Error(ctx, xerror.NewInvalidPathParamError(param))
				ctx.Abort()
				return
			}
		}

		// Validation passed, continue processing
		ctx.Next()
	}
}
