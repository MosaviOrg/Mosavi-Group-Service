package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

const (
	mossAPIRequestTimeout = 3 * time.Second
)

type mossAPIResult[T any] struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data T      `json:"data"`
}

type mossEphemeralConfig struct {
	Type    string `json:"type"`
	ChatID  string `json:"chatId"`
	TTLSecs int64  `json:"ttlSecs"`
	Enabled bool   `json:"enabled"`
}

func (s *GroupService) UpgradeGroups(apiCtx *apicontext.ApiContext, params req.PostGroupUpgradeParams) (res.PostGroupUpgradeResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	var response res.PostGroupUpgradeResponseData
	if len(params.GroupList) == 0 {
		return response, xerror.RequestParamsError
	}

	successList := make([]string, 0)
	failedList := make([]string, 0)

	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		return response, xerror.MissingPubkeyError
	}

	for _, item := range params.GroupList {
		groupID := strings.TrimSpace(item.GroupID)
		if !validateUpgradeItem(item) {
			logger.Debugf("%s UpgradeGroups - invalid parameters, GroupID: %s", constants.LogPrefixService, groupID)
			failedList = append(failedList, groupID)
			continue
		}

		group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
		if err != nil || group == nil {
			logger.Warnf("%s UpgradeGroups - group does not exist or the query failed, GroupID: %s, Err: %v", constants.LogPrefixService, groupID, log.SafeErr(err))
			failedList = append(failedList, groupID)
			continue
		}

		// the caller must be a current member and hold the genkey of the reported version, otherwise the burn-after-reading lookup is not made and no data is written
		if !s.config.Basic.GroupUpgradeAuthCheckDisabled {
			allowed, err := s.canUpgradeGroup(apiCtx, groupID, item.GenkeyVer, operatorPubkey)
			if err != nil || !allowed {
				logger.Debugf("%s UpgradeGroups - the caller is not allowed to upgrade this group, GroupID: %s, Ver: %d, Err: %v",
					constants.LogPrefixService, groupID, item.GenkeyVer, log.SafeErr(err))
				failedList = append(failedList, groupID)
				continue
			}
		}

		metadataVer := item.GenkeyVer
		metadataHistory, err := s.groupMetadataRepo.GetMetadataHistoryByGroupIDAndVer(apiCtx, groupID, metadataVer)
		if err != nil {
			logger.Warnf("%s UpgradeGroups - failed to query metadata_history, GroupID: %s, Ver: %d, Err: %v",
				constants.LogPrefixService, groupID, metadataVer, log.SafeErr(err))
			failedList = append(failedList, groupID)
			continue
		}

		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadata(apiCtx, groupID)
		if err != nil {
			logger.Warnf("%s UpgradeGroups - failed to query the latest metadata, GroupID: %s, Err: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			failedList = append(failedList, groupID)
			continue
		}

		var burnAfterReadJSON datatypes.JSON
		needBackfillBurnAfterRead := false
		if latestMetadata != nil && len(latestMetadata.BurnAfterRead) > 0 {
			burnAfterReadJSON = latestMetadata.BurnAfterRead
		} else {
			needBackfillBurnAfterRead = true
			burnAfterReadJSON, err = s.fetchGroupBurnAfterReadFromMossAPI(apiCtx, groupID)
			if err != nil {
				logger.Warnf("%s UpgradeGroups - failed to get the burn_after_read configuration from Mosavi-Api-Service, GroupID: %s, Err: %v",
					constants.LogPrefixService, groupID, log.SafeErr(err))
				// On back-to-origin failure degrade to the disabled state, to avoid failing the upgrade flow
				burnAfterReadJSON = defaultBurnAfterReadJSON()
			}
		}

		if metadataHistory != nil && group.Seed != "" && !needBackfillBurnAfterRead {
			successList = append(successList, groupID)
			continue
		}

		err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
			if group.Seed == "" {
				if err := s.groupRepo.UpdateSeedWithTx(apiCtx, tx, groupID, item.Seed); err != nil {
					return err
				}
			}

			// the disband state is written together with the old group data only when the metadata of this version is backfilled; when this version already has metadata
			// (only seed / burn_after_read are backfilled) the disband state cannot be changed through upgrade, and disbanding must go through /disband (group owner check)
			applyDisbanded := metadataHistory == nil || s.config.Basic.GroupUpgradeAuthCheckDisabled
			if applyDisbanded && item.Metadata.IsDisbanded != nil && *item.Metadata.IsDisbanded {
				if err := s.groupRepo.UpdateIsDisbandedWithTx(apiCtx, tx, groupID, *item.Metadata.IsDisbanded); err != nil {
					return err
				}
			}

			metadataCreated := false
			if metadataHistory == nil {
				minAppVersion := group.MinAppVersion
				if minAppVersion == "" {
					minAppVersion = model.EnvConfig.Basic.GetMinAppVersion()
				}

				// If CreatedAt is not passed in, use the current time
				createdAtTimeStamp := item.Metadata.CreatedAt * 1000 // convert to milliseconds
				if createdAtTimeStamp <= 0 {
					createdAtTimeStamp = time.Now().UnixMilli()
				}

				metadata := &modelGorm.GroupMetadataHistory{
					GroupID:                  groupID,
					Ver:                      metadataVer,
					NameEnc:                  item.Metadata.Name,
					PictureEnc:               item.Metadata.Picture,
					NoticeEnc:                item.Metadata.Notice,
					RequireReview:            *item.Metadata.RequireReview,
					Disbanded:                *item.Metadata.IsDisbanded,
					MinAppVersion:            minAppVersion,
					EncryptPubkeyForMetadata: item.Metadata.MetadataEncryptPubkey,
					BurnAfterRead:            burnAfterReadJSON,
					InsertedAt:               createdAtTimeStamp,
				}

				if _, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadata); err != nil {
					return err
				}
				metadataCreated = true
			}

			// When the latest metadata lacks burn_after_read, backfill all metadata records of the group with the configuration from Mosavi-Api-Service
			if needBackfillBurnAfterRead {
				if err := s.groupMetadataRepo.UpdateBurnAfterReadByGroupIDWithTx(apiCtx, tx, groupID, burnAfterReadJSON); err != nil {
					return err
				}
			}

			if !metadataCreated {
				return nil
			}

			tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
			payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionUpgradeGroup}))
			changeLog := modelGorm.GroupChangeLog{
				TraceID:     apiCtx.GetTraceId(),
				GroupID:     groupID,
				Ver:         metadataVer,
				ChangeType:  constants.ChangeTypeMetadata,
				ActorPubkey: operatorPubkey,
				Payload:     payload,
			}
			return s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, []modelGorm.GroupChangeLog{changeLog})
		})
		if err != nil {
			logger.Warnf("%s UpgradeGroups - upgrade failed, GroupID: %s, Err: %v", constants.LogPrefixService, groupID, log.SafeErr(err))
			failedList = append(failedList, groupID)
			continue
		}

		successList = append(successList, groupID)
	}

	response = res.PostGroupUpgradeResponseData{
		SuccessList: successList,
		FailedList:  failedList,
	}

	msg := "failed"
	if len(successList) > 0 && len(failedList) > 0 {
		msg = "partial_success"
	} else if len(failedList) == 0 {
		msg = "success"
	}
	response.UpgradeResult = msg

	return response, nil
}

// canUpgradeGroup: upgrade is a member submitting the old group metadata to the server (the client decrypts the old metadata with its own genkey returned by GET /v1/groups/latestGenkey/list
// and submits it, genkeyVer being the version of that genkey). So the caller must be a current member
// and hold the genkey of the genkeyVer generation; non-existent version numbers, non-members and members who have left are all rejected.
func (s *GroupService) canUpgradeGroup(apiCtx *apicontext.ApiContext, groupID string, genkeyVer int64, operatorPubkey string) (bool, error) {
	member, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, operatorPubkey)
	if err != nil {
		return false, err
	}
	if member == nil {
		return false, nil
	}
	return s.groupKeyRepo.HasGenKeyForMemberAndVer(apiCtx, groupID, operatorPubkey, genkeyVer)
}

func defaultBurnAfterReadJSON() datatypes.JSON {
	return datatypes.JSON(mustMarshal(req.BurnAfterRead{
		Type: 0,
		TTL:  0,
	}))
}

func validateUpgradeItem(item req.GroupUpgradeItem) bool {
	if strings.TrimSpace(item.GroupID) == "" {
		return false
	}
	if strings.TrimSpace(item.Seed) == "" {
		return false
	}
	if item.GenkeyVer <= 0 {
		return false
	}
	if strings.TrimSpace(item.Metadata.Name) == "" {
		return false
	}
	if item.Metadata.RequireReview == nil {
		return false
	}
	if strings.TrimSpace(item.Metadata.MetadataEncryptPubkey) == "" {
		return false
	}
	return true
}

func (s *GroupService) fetchGroupBurnAfterReadFromMossAPI(apiCtx *apicontext.ApiContext, groupID string) (datatypes.JSON, error) {
	baseURL := strings.TrimSpace(s.config.Basic.MossApiBaseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("api service base url (MossApiBaseURL) is empty")
	}

	path := fmt.Sprintf("%s/%s", s.config.Basic.MossGroupEphemeralConfigPath, groupID)
	url := fmt.Sprintf("%s%s", s.config.Basic.MossApiBaseURL, path)

	reqHandle, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	data := make(map[string]interface{})
	headers, err := request.MossApiReqHeaderParse(s.config, http.MethodGet, path, "", data)
	if err != nil {
		return nil, fmt.Errorf("failed to parse request header: %v", err)
	}
	for s, v := range headers {
		reqHandle.Header.Set(s, v)
	}
	reqHandle.Header.Set("Content-Type", "application/json")
	apiCtx.WriteTraceIdsToRequest(reqHandle)

	client := &http.Client{Timeout: mossAPIRequestTimeout}
	resp, err := client.Do(reqHandle)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected api service status: %d", resp.StatusCode)
	}

	var result mossAPIResult[mossEphemeralConfig]
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if result.Code != 0 {
		return nil, fmt.Errorf("api service business error: code=%d msg=%s", result.Code, result.Msg)
	}

	// Aligned with the current burn_after_read semantics of GroupService: Type=1 means enabled, Type=0 means disabled
	burnAfterRead := req.BurnAfterRead{
		Type: 0,
		TTL:  0,
	}
	if result.Data.Enabled && result.Data.TTLSecs > 0 {
		burnAfterRead.Type = 1
		burnAfterRead.TTL = result.Data.TTLSecs
	}

	burnAfterReadBytes, err := json.Marshal(burnAfterRead)
	if err != nil {
		return nil, err
	}

	return datatypes.JSON(burnAfterReadBytes), nil
}
