package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/cron"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// Controller related to triggering cron jobs.
// Invoked through the internal API by an external scheduler.
type Cron struct {
	fx.In

	OwnerTransferExpireHandler *cron.OwnerTransferExpireHandler
	InternalRoute              *gin.RouterGroup `name:"internal-api-v1"`
}

// RegisterCron registers the routes that trigger cron jobs.
func RegisterCron(c Cron) {
	u := c.InternalRoute.Group(constants.RouteGroupRootPathGroup)
	u.POST(constants.RouteCronOwnerTransferExpire, c.ExpireOwnerTransfers)
}

// ExpireOwnerTransfers godoc
// @Summary Scan and process expired group owner transfer records
// @Description Triggered periodically by an external scheduler; scans expired pending transfer records, updates their status and sends push notifications
// @Tags Internal Cron
// @Produce json
// @Success 0 {object} object{code=int,msg=string,data=ExpireOwnerTransfersResponseData} "success"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /internal/v1/groups/cron/owner-transfer-expire [post]
func (c *Cron) ExpireOwnerTransfers(ctx *gin.Context) {
	log.Debugf("%s ExpireOwnerTransfers - received expiry scan request",
		constants.LogPrefixController)

	count, err := c.OwnerTransferExpireHandler.Execute()
	if err != nil {
		response.LogError(log.WithContext(ctx), err, "%s ExpireOwnerTransfers - execution failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	if count > 0 {
		log.Infof("%s ExpireOwnerTransfers - expired owner transfer requests: %d", constants.LogPrefixController, count)
	} else {
		log.Debugf("%s ExpireOwnerTransfers - no expired owner transfer requests", constants.LogPrefixController)
	}
	response.Success(ctx, ExpireOwnerTransfersResponseData{
		ExpiredCount: count,
	})
}

// ExpireOwnerTransfersResponseData is the expiry scan response data.
type ExpireOwnerTransfersResponseData struct {
	ExpiredCount int `json:"expiredCount" example:"3"` // number of expired records processed in this run
}
