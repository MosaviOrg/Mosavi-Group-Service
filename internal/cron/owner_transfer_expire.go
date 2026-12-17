package cron

import (
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
)

// OwnerTransferExpireHandler is the scheduled task handler for expired group owner transfers.
// Triggered through the API endpoint by an external scheduler.
type OwnerTransferExpireHandler struct {
	groupOwnerRepo       *repo.GroupOwnerRepo
	ownerTransferService *service.GroupOwnerTransferService
}

func NewOwnerTransferExpireHandler(
	groupOwnerRepo *repo.GroupOwnerRepo,
	ownerTransferService *service.GroupOwnerTransferService,
) *OwnerTransferExpireHandler {
	return &OwnerTransferExpireHandler{
		groupOwnerRepo:       groupOwnerRepo,
		ownerTransferService: ownerTransferService,
	}
}

// Execute scans and processes expired transfer records.
// Returns the number of expired records processed in this run and a possible error.
func (h *OwnerTransferExpireHandler) Execute() (int, error) {
	log.Debugf("%s OwnerTransferExpireHandler - start scanning expired pending transfer records", constants.LogPrefixService)

	ctx := apicontext.New()
	now := time.Now().UnixMilli()

	// Atomically update status=expired and return the records actually updated, to avoid wrong pushes under concurrency
	transfers, err := h.groupOwnerRepo.UpdateExpiredPendingTransfers(ctx, now)
	if err != nil {
		log.Debugf("%s OwnerTransferExpireHandler - failed to update expired records: %v", constants.LogPrefixService, log.SafeErr(err))
		return 0, err
	}

	if len(transfers) == 0 {
		log.Debugf("%s OwnerTransferExpireHandler - no expired records", constants.LogPrefixService)
		return 0, nil
	}

	log.Debugf("%s OwnerTransferExpireHandler - updated %d records to expired, start pushing", constants.LogPrefixService, len(transfers))

	for _, t := range transfers {
		h.ownerTransferService.ProcessExpiredTransfer(ctx, t)
	}

	return len(transfers), nil
}
