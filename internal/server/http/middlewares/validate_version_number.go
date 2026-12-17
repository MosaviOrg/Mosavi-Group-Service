package middlewares

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// ValidateVersionNumber returns a middleware that validates the version number
// Used to validate that the versionNumber in the request is consistent with the version number in the database
// It must be used after ValidatePathParams, to make sure group_id already exists
func ValidateVersionNumber(groupRepo *repo.GroupRepo) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		// Create the API context
		apiCtx := apicontext.NewApiContext(ctx)
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// Get the group ID (should already be validated by ValidatePathParams)
		groupID := ctx.Param(constants.ParamGroupID)
		if groupID == "" {
			// If group_id is empty, the middleware is misconfigured
			logger.Errorf("%s ValidateVersionNumber - misconfiguration: group_id parameter not found", constants.LogPrefixMiddleware)
			response.Error(ctx, xerror.InternalServerError)
			ctx.Abort()
			return
		}

		// Read the request body
		bodyBytes, err := io.ReadAll(ctx.Request.Body)
		if err != nil {
			logger.Debugf("%s ValidateVersionNumber - failed to read request body: %v", constants.LogPrefixMiddleware, log.SafeErr(err))
			response.Error(ctx, xerror.RequestParamsFormatError)
			ctx.Abort()
			return
		}

		// Restore the request body for later use
		ctx.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		// Parse the request body and extract versionNumber
		var requestBody req.VersionNumberRequestBody
		if err := json.Unmarshal(bodyBytes, &requestBody); err != nil {
			logger.Debugf("%s ValidateVersionNumber - failed to parse versionNumber: %v", constants.LogPrefixMiddleware, log.SafeErr(err))
			response.Error(ctx, xerror.RequestParamsFormatError)
			ctx.Abort()
			return
		}

		// Query the group information from the database
		group, err := groupRepo.GetByGroupID(apiCtx, groupID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s ValidateVersionNumber - group does not exist: %s", constants.LogPrefixMiddleware, groupID)
				response.Error(ctx, xerror.GroupNotFound)
			} else {
				logger.Errorf("%s ValidateVersionNumber - failed to query group, GroupID: %s: %s", constants.LogPrefixMiddleware, groupID, log.SafeErr(err))
				response.Error(ctx, xerror.DatabaseError)
			}
			ctx.Abort()
			return
		}

		// Validate each version number
		versionChecks := []req.VersionCheck{
			{Field: constants.VersionFieldMember, Expected: group.MemberVer, Actual: requestBody.VersionNumber.MemberVer},
			{Field: constants.VersionFieldGenkey, Expected: group.GenkeyVer, Actual: requestBody.VersionNumber.GenkeyVer},
			{Field: constants.VersionFieldMetadata, Expected: group.MetadataVer, Actual: requestBody.VersionNumber.MetadataVer},
		}

		for _, check := range versionChecks {
			if check.Expected != check.Actual {
				logger.Debugf("%s ValidateVersionNumber - version mismatch: GroupID=%s, Field=%s, Expected=%d, Actual=%d",
					constants.LogPrefixMiddleware, groupID, check.Field, check.Expected, check.Actual)
				response.Error(ctx, xerror.NewVersionMismatchError(check.Field, check.Expected, check.Actual))
				ctx.Abort()
				return
			}
		}

		logger.Debugf("%s ValidateVersionNumber - version validation passed: GroupID=%s", constants.LogPrefixMiddleware, groupID)
		ctx.Next()
	}
}
