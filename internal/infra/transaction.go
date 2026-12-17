package infra

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/gorm"
)

// TransactionManager is the transaction manager
type TransactionManager struct {
	db *Client
}

// TransactionOptions are the transaction options
type TransactionOptions struct {
	// PreCheck is the check function run before the transaction (executed outside the transaction; if it fails the transaction is not started)
	PreCheck func(apiCtx *apicontext.ApiContext) error
	// PostCommit is the callback run after the transaction commits (executed outside the transaction)
	PostCommit func(apiCtx *apicontext.ApiContext) error
}

// NewTransactionManager creates a transaction manager
func NewTransactionManager(db *Client) *TransactionManager {
	return &TransactionManager{db: db}
}

// WithTransaction runs a function in a transaction (basic method)
func (tm *TransactionManager) WithTransaction(ctx *apicontext.ApiContext, fn func(tx *gorm.DB) error) error {
	return tm.WithTransactionAndOptions(ctx, nil, fn)
}

// WithTransactionAndOptions runs a function in a transaction (with options).
// Errors are returned to the caller unchanged and only logged at DEBUG here: the caller logs them where they end the
// request (business refusals returned from inside the transaction are not server faults).
func (tm *TransactionManager) WithTransactionAndOptions(
	ctx *apicontext.ApiContext,
	opts *TransactionOptions,
	fn func(tx *gorm.DB) error,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	// 1. Run the pre-transaction check (if any)
	if opts != nil && opts.PreCheck != nil {
		logger.Debugf("[Transaction] Executing pre-check")
		if err := opts.PreCheck(subCtx); err != nil {
			logger.Debugf("[Transaction] Pre-check failed: %v", log.SafeErr(err))
			return err
		}
	}

	// 2. Begin the transaction
	logger.Debugf("[Transaction] Begin transaction")
	err := tm.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := fn(tx); err != nil {
			logger.Debugf("[Transaction] Transaction rolled back: %v", log.SafeErr(err))
			return err
		}
		logger.Debugf("[Transaction] Transaction committed successfully")
		return nil
	})

	// 3. If the transaction succeeded and there is a PostCommit callback, run it
	if err == nil && opts != nil && opts.PostCommit != nil {
		logger.Debugf("[Transaction] Executing post-commit callback")
		if postErr := opts.PostCommit(subCtx); postErr != nil {
			logger.Debugf("[Transaction] Post-commit callback failed: %v", log.SafeErr(postErr))
			// Note: a PostCommit failure does not roll back the transaction (it is already committed)
			// Whether to return an error here can be decided by the business requirements
			return postErr
		}
	}

	return err
}

// GetDB gets the database connection (for non-transactional operations)
func (tm *TransactionManager) GetDB() *gorm.DB {
	return tm.db.DB
}
