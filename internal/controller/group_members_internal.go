// group_members_internal.go is the service-to-service internal API: get the pubkey list of active group members.
//
// Design reference:
//   - called within the same VPC, no pubkey / version number / encryption validation
//   - the route is mounted under InternalAPIV1Prefix (/internal/v1), in the same group as the cron endpoints
//   - Phase 1 relies on Security Group isolation only; Phase 2 can add an X-Service-Token middleware

package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// GroupMembersInternal is the internal API controller (service-to-service)
type GroupMembersInternal struct {
	fx.In

	Service       *service.GroupMembersInternalService
	InternalRoute *gin.RouterGroup `name:"internal-api-v1"`
}

// RegisterGroupMembersInternal registers /internal/v1/groups/:group_id/members
func RegisterGroupMembersInternal(c GroupMembersInternal) {
	u := c.InternalRoute.Group(constants.RouteGroupRootPathGroup)
	u.GET(constants.RouteInternalGroupMembers, c.GetActiveMembers)
}

// GetActiveMembersResponse is the response body.
//
// The field name groupMembers is aligned with Mosavi-Api-Service `/api/v1/group/members`, so that
// downstream consumers such as a push server can reuse their existing HTTP client without changing struct tags.
type GetActiveMembersResponse struct {
	GroupMembers []string `json:"groupMembers"`
}

// GetActiveMembers godoc
// @Summary Get the pubkey list of active group members (internal API)
// @Description Service-to-service call, no pubkey validation required. Returns the members with left_at IS NULL.
// @Tags Internal
// @Produce json
// @Param group_id path string true "Group ID"
// @Success 0 {object} object{code=int,msg=string,data=GetActiveMembersResponse} "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /internal/v1/groups/{group_id}/members [get]
func (c *GroupMembersInternal) GetActiveMembers(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	groupID := ctx.Param(constants.ParamGroupID)
	if groupID == "" {
		logger.Debugf("%s GroupMembersInternal.GetActiveMembers - group_id is empty", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsError)
		return
	}

	members, err := c.Service.GetActiveMembers(apiCtx, groupID)
	if err != nil {
		response.LogError(logger, err, "%s GroupMembersInternal.GetActiveMembers - query failed GroupID=%s", constants.LogPrefixController, groupID)
		response.Error(ctx, xerror.InternalServerError)
		return
	}

	logger.Debugf("%s GroupMembersInternal.GetActiveMembers - query succeeded GroupID=%s Count=%d",
		constants.LogPrefixController, groupID, len(members))
	response.Success(ctx, GetActiveMembersResponse{GroupMembers: members})
}
