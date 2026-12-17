package repo

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

type GroupDecryptionErrorRepo struct {
	db *infra.Client
}

func NewGroupDecryptionErrorRepo(db *infra.Client) *GroupDecryptionErrorRepo {
	return &GroupDecryptionErrorRepo{db: db}
}

// Create creates a decryption error record
func (r *GroupDecryptionErrorRepo) Create(ctx *apicontext.ApiContext, errorRecord *modelGorm.GroupDecryptionError) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupDecryptionErrorRepo.Create - create decryption error record, TraceID: %s, ErrorType: %s",
		constants.LogPrefixRepo, errorRecord.TraceID, errorRecord.ErrorType)

	if err := r.db.DB.Create(errorRecord).Error; err != nil {
		logger.Debugf("%s GroupDecryptionErrorRepo.Create - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupDecryptionErrorRepo.Create - create succeeded, ID: %d", constants.LogPrefixRepo, errorRecord.ID)
	return nil
}
