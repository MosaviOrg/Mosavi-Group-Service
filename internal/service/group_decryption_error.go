package service

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
)

type GroupDecryptionErrorService struct {
	decryptionErrorRepo *repo.GroupDecryptionErrorRepo
}

func NewGroupDecryptionErrorService(
	decryptionErrorRepo *repo.GroupDecryptionErrorRepo,
) *GroupDecryptionErrorService {
	return &GroupDecryptionErrorService{
		decryptionErrorRepo: decryptionErrorRepo,
	}
}

// ReportDecryptionError reports a decryption error
//
// Description:
//
//	Receives reports of client decryption failures and stores them in the database for analysis and resolution
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - params: decryption error report parameters
//
// Returns:
//   - error: error information
func (s *GroupDecryptionErrorService) ReportDecryptionError(
	apiCtx *apicontext.ApiContext,
	params req.PostDecryptionErrorReportParams,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s ReportDecryptionError - start handling decryption error report, TraceID: %s, ErrorType: %s",
		constants.LogPrefixService, params.TraceID, params.ErrorType)

	// Get the operator public key (from the header)
	pubkey := apiCtx.GetPubkey()
	if pubkey == "" {
		logger.Debugf("%s ReportDecryptionError - operator public key is empty, continuing", constants.LogPrefixService)
	}

	// Get the User-Agent (the raw string from the header)
	userAgent := apiCtx.GetRawUserAgent()
	if userAgent == "" {
		logger.Debugf("%s ReportDecryptionError - User-Agent is empty", constants.LogPrefixService)
	}

	// Build the error record (InsertedAt and UpdatedAt are filled in automatically by the GORM Callback)
	errorRecord := &modelGorm.GroupDecryptionError{
		TraceID:   params.TraceID,
		GroupID:   params.GroupID,
		Pubkey:    pubkey,
		ErrorType: params.ErrorType,
		ErrorData: params.ErrorData,
		UserAgent: userAgent,
		Resolved:  false,
		Notes:     "",
	}

	// Store in the database
	if err := s.decryptionErrorRepo.Create(apiCtx, errorRecord); err != nil {
		logger.Debugf("%s ReportDecryptionError - failed to store the decryption error record: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s ReportDecryptionError - decryption error reported, ID: %d", constants.LogPrefixService, errorRecord.ID)
	return nil
}
