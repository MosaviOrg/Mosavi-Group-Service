package middlewares

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
	"github.com/gin-gonic/gin"
)

// BusinessValidate is the business parameter validation middleware
// Used to validate the required business parameters of a request (the Pubkey header). The client version (User-Agent)
// is not checked: every client is handled the same way.
func BusinessValidate() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		// Create the API context
		apiCtx := apicontext.NewApiContext(ctx)
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// Check that Pubkey exists
		if apiCtx.GetPubkey() == "" {
			logger.Debugf("%s BusinessValidate - request is missing the %s header", constants.LogPrefixMiddleware, constants.HeaderPubkey)
			response.Error(ctx, xerror.NewMissingPubkeyError(constants.HeaderPubkey))
			ctx.Abort() // abort request processing
			return
		}

		// Validation passed, continue processing
		ctx.Next()
	}
}
