package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

type SwitchboardHelperService struct {
	switchboardClient *SwitchboardClient
	config            model.Env
}

func NewSwitchboardHelperService(
	config model.Env,
	switchboardClient *SwitchboardClient,
) *SwitchboardHelperService {
	return &SwitchboardHelperService{
		switchboardClient: switchboardClient,
		config:            config,
	}
}

// MemberWithKey is the wrapper structure of a member and their encrypted key (for push messages)
type MemberWithKey struct {
	Member         *modelGorm.GroupMember // member information
	EncryptedKey   string                 // the member's encrypted key (used for genkey.encryptedKey)
	OperatorPubkey string                 // public key of the operator (used for genkey.encryptPubkey, the group owner when creating a group)
}

// SendSwitchboardNotificationConcurrently sends Switchboard notifications concurrently to the target members
//
// Description:
//   - modifies the genkey in the message dynamically for each target member, then sends concurrently
//   - supports any response type that contains a Genkey field
//   - uses a worker pool to limit concurrency, avoiding OOM
//   - uses an independent background context, to avoid context canceled caused by the end of the HTTP request
//
// Parameters:
//   - apiCtx: API context (used only to get the trace ID and for logging)
//   - targetPubkeys: target member map (pubkey -> MemberWithKey), containing the encryptedKey of each member
//   - message: message template (copied for each member and the genkey modified)
//
// Returns:
//   - successCount: number of successful sends
//   - failCount: number of failed sends
func (s *SwitchboardHelperService) SendSwitchboardNotificationConcurrently(
	apiCtx *apicontext.ApiContext,
	targetPubkeys map[string]*MemberWithKey,
	message interface{},
) (int32, int32) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(targetPubkeys) == 0 {
		logger.Debugf("%s sendSwitchboardNotificationConcurrently - no target members to send to", constants.LogPrefixService)
		return 0, 0
	}

	logger.Debugf("%s sendSwitchboardNotificationConcurrently - start sending messages concurrently, target members: %d, traceId: %s",
		constants.LogPrefixService, len(targetPubkeys), apiCtx.GetTraceId())

	// Create an independent background context, to avoid context canceled caused by the end of the HTTP request
	// Set a 30 second timeout, enough for the push to finish
	pushCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Create a new ApiContext (reusing the trace ID but using an independent context)
	pushApiCtx := &apicontext.ApiContext{
		Context:     pushCtx,
		TraceId:     apiCtx.GetTraceId(),
		RootTraceId: apiCtx.GetRootTraceId(),
		Pubkey:      apiCtx.GetPubkey(),
	}

	// Use a worker pool to limit concurrency (avoids creating too many goroutines)
	const maxWorkers = 50 // at most 50 concurrent workers
	workerCount := len(targetPubkeys)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}

	// Create the task channel (with a limited buffer, balancing memory and performance)
	type task struct {
		pubkey        string
		memberWithKey *MemberWithKey
	}
	// The buffer size is set to the total number of tasks, to make sure all tasks can be put in immediately
	// This avoids blocking the producer goroutine
	taskChan := make(chan task, len(targetPubkeys))

	// Put all tasks into the channel before starting the workers (avoids goroutine leaks)
	// If tasks were put in a separate goroutine, when workers exit early because of a context timeout,
	// the producer goroutine could block forever on taskChan <- ...
	for pubkey, mwk := range targetPubkeys {
		taskChan <- task{pubkey: pubkey, memberWithKey: mwk}
	}
	close(taskChan)

	// Concurrency counters
	var wg sync.WaitGroup
	successCount := int32(0)
	failCount := int32(0)
	// The first failure reason, for the single summary line (the per-target lines are DEBUG)
	var firstFailure string
	var firstFailureOnce sync.Once
	noteFailure := func(reason string) {
		firstFailureOnce.Do(func() { firstFailure = reason })
	}

	// Start the worker pool
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func(workerID int) {
			// Add panic recovery, so that a panic of a single worker does not crash the whole service
			defer func() {
				if r := recover(); r != nil {
					logger.Recovered("switchboard notification worker", r)
					atomic.AddInt32(&failCount, 1)
					noteFailure("worker panic")
				}
				wg.Done()
			}()

			for t := range taskChan {
				// Check whether the context has timed out / been cancelled
				select {
				case <-pushCtx.Done():
					logger.Debugf("%s sendSwitchboardNotificationConcurrently - Context cancelled / timed out, stop sending, Worker: %d",
						constants.LogPrefixService, workerID)
					atomic.AddInt32(&failCount, int32(len(taskChan)+1)) // +1 is the current task
					return
				default:
					// Continue processing
				}

				// Build a customized message for this member (copy message and modify the genkey)
				memberMessage := buildMemberMessage(message, t.memberWithKey.EncryptedKey, t.memberWithKey.OperatorPubkey)

				// Serialize the message
				jsonData, err := json.Marshal(memberMessage)
				if err != nil {
					logger.Debugf("%s sendSwitchboardNotificationConcurrently - serialization failed, Target: %s, Error: %v",
						constants.LogPrefixService, logmask.Pubkey(t.pubkey), log.SafeErr(err))
					atomic.AddInt32(&failCount, 1)
					noteFailure("serialization failed: " + err.Error())
					continue
				}

				// Check the message size (Switchboard usually has a size limit, such as 1MB)
				const maxMessageSize = 1024 * 1024 // 1MB
				if len(jsonData) > maxMessageSize {
					logger.Debugf("%s sendSwitchboardNotificationConcurrently - message too large, Target: %s, Size: %d bytes (max: %d)",
						constants.LogPrefixService, logmask.Pubkey(t.pubkey), len(jsonData), maxMessageSize)
					atomic.AddInt32(&failCount, 1)
					noteFailure("message too large")
					continue
				}

				// Send with an independent pushApiCtx, to avoid context canceled
				if err := s.switchboardClient.SendForward(pushApiCtx, []string{t.pubkey}, jsonData); err != nil {
					logger.Debugf("%s sendSwitchboardNotificationConcurrently - send failed, Target: %s, Error: %s",
						constants.LogPrefixService, logmask.Pubkey(t.pubkey), log.SafeErr(err))
					atomic.AddInt32(&failCount, 1)
					noteFailure("send failed: " + log.SafeErr(err))
				} else {
					atomic.AddInt32(&successCount, 1)
				}
			}
		}(i)
	}

	// Wait for all sends to finish
	wg.Wait()

	// Check whether the context has timed out
	if errors.Is(pushCtx.Err(), context.DeadlineExceeded) {
		logger.Warnf("%s sendSwitchboardNotificationConcurrently - push timed out (30 seconds), some messages may not have been sent",
			constants.LogPrefixService)
	}

	// One line per notification: WARN when some targets were not reached (with the first reason), DEBUG otherwise
	if failCount > 0 {
		logger.Warnf("%s sendSwitchboardNotificationConcurrently - Switchboard messages sent, succeeded: %d/%d, failed: %d, first failure: %s",
			constants.LogPrefixService, successCount, len(targetPubkeys), failCount, firstFailure)
	} else {
		logger.Debugf("%s sendSwitchboardNotificationConcurrently - Switchboard messages sent, succeeded: %d/%d",
			constants.LogPrefixService, successCount, len(targetPubkeys))
	}

	return successCount, failCount
}

// SendSwitchboardNotificationAsync runs SendSwitchboardNotificationConcurrently in its own goroutine; a panic there is
// logged with its stack and does not stop the process.
func (s *SwitchboardHelperService) SendSwitchboardNotificationAsync(
	apiCtx *apicontext.ApiContext,
	targetPubkeys map[string]*MemberWithKey,
	message interface{},
) {
	go func() {
		defer log.RecoverAndLog("switchboard notification")
		s.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)
	}()
}

// buildMemberMessage builds the message for the given member (copies the message and replaces the genkey)
func buildMemberMessage(
	message interface{},
	encryptedKey string,
	operatorPubkey string, // public key of the operator (the group owner when creating a group)
) interface{} {
	// Use type assertions to handle the different message structures

	// 1. Support the generic dto.Message[T] structure (recommended)
	switch msg := message.(type) {
	case dto.Message[res.PostCreateGroupResponseData]:
		// Copy the message
		memberMsg := msg
		// Replace the genkey
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,   // the member's encrypted key
				EncryptPubkey: operatorPubkey, // public key of the operator (the group owner)
			}
		}
		return memberMsg

	case dto.Message[res.PostMemberOperationResponseData]:
		// Copy the message
		memberMsg := msg
		// Replace the genkey
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case dto.Message[dto.QuitGroupMessageData]:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &dto.Genkey{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case dto.Message[dto.GroupMessageData]:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &dto.Genkey{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case dto.Message[res.PostOwnerTransferHandleResponseData]:
		// Group owner transfer accept response
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	// 2. Compatible with the old anonymous structs (to be removed gradually)
	case struct {
		Action string                          `json:"action"`
		Data   res.PostCreateGroupResponseData `json:"data"`
	}:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case struct {
		Action string                              `json:"action"`
		Data   res.PostMemberOperationResponseData `json:"data"`
	}:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case struct {
		Action string                                  `json:"action"`
		Data   res.PostOwnerTransferHandleResponseData `json:"data"`
	}:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	case dto.Message[res.PostGenkeyUpdateResponseData]:
		memberMsg := msg
		if encryptedKey != "" {
			memberMsg.Data.Genkey = &res.GenkeyResponse{
				EncryptedKey:  encryptedKey,
				EncryptPubkey: operatorPubkey,
			}
		}
		return memberMsg

	default:
		// For unsupported message types, return the original message directly (the genkey cannot be modified)
		// If a new message type needs to be supported, add the corresponding case above
		return message
	}
}
