package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	_ "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

type GroupNotice struct {
	fx.In

	GroupNoticeService *service.GroupNoticeService
	Route              *gin.RouterGroup `name:"api-v1"`
	Config             model.Env
}

// RegisterGroupNotice registers the group notice endpoints.
// Currently exposes GET /v1/groups/notices and POST /v1/groups/removeNotices.
func RegisterGroupNotice(c GroupNotice) {
	u := c.Route.Group(constants.RouteGroupRootPathGroup)

	u.GET(constants.RouteGroupRootSubPathGetGroupNotices, c.GetGroupNotices)
	u.POST(constants.RouteGroupRootSubPathRemoveGroupNotices, c.RemoveGroupNotices)
}

// GetGroupNotices godoc
// @Summary Get group notice list
// @Description Get the current user's group notice snapshot and advance the read watermark
// @Tags Group Notice
// @Produce json
// @Param pubkey header string true "User public key"
// @Success 0 {object} res.Result[res.GetGroupNoticesResponseData] "success"
// @Failure 6404 {object} map[string]interface{} "pubkey is required"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/notices [get]
// GetGroupNotices returns the group notice snapshot.
// The service handles the unread boundary calculation and the watermark advance in one place.
func (c *GroupNotice) GetGroupNotices(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	result, err := c.GroupNoticeService.GetGroupNotices(apiCtx)
	if err != nil {
		response.LogError(logger, err, "%s GetGroupNotices - failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// RemoveGroupNotices godoc
// @Summary Delete group notices
// @Description The request body is required. When noticeIds is non-empty the specified group notices are deleted; when noticeIds is an empty array all read group notices of the current user are cleared
// @Tags Group Notice
// @Accept json
// @Produce json
// @Param pubkey header string true "User public key"
// @Param data body req.RemoveGroupNoticesParams true "Delete group notices parameters: delete one {\"noticeIds\":[\"12345\"]}; clear all (read ones only) {\"noticeIds\":[]}"
// @Success 0 {object} res.Result[res.RemoveGroupNoticesResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6404 {object} map[string]interface{} "pubkey is required"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/removeNotices [post]
// RemoveGroupNotices deletes group notices.
// noticeIds in the request body must be passed explicitly; an empty array means only the current user's read notices are cleared.
func (c *GroupNotice) RemoveGroupNotices(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	bodyData, err := request.BodyParse[req.RemoveGroupNoticesParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s RemoveGroupNotices - parse request failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	result, err := c.GroupNoticeService.RemoveGroupNotices(apiCtx, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s RemoveGroupNotices - failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}
