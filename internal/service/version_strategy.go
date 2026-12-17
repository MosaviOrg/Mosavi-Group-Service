package service

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
)

// VersionCalculator is the function type of a version number calculator
// Return values: new version number, whether it changed
type VersionCalculator func(current *modelGorm.Group) (newVer int64, isChanged bool)

// VersionStrategy is the version number upgrade strategy
type VersionStrategy struct {
	MemberVer   VersionCalculator
	GenkeyVer   VersionCalculator
	MetadataVer VersionCalculator
}

// ChangedVersionInfo is the information of a changed version
type ChangedVersionInfo struct {
	ChangeType string // member/genkey/metadata (use constants.ChangeType*)
	NewVer     int64  // new version number
}

// versionStrategyMapping is the version number upgrade strategy map
// According to the operation type (action), returns the corresponding version number upgrade strategy
var versionStrategyMapping = map[string]VersionStrategy{
	// Create group: all version numbers are set to the initial version (1)
	constants.ActionCreate: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return constants.InitialVersion, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return constants.InitialVersion, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return constants.InitialVersion, true },
	},
	// Add members: member, genkey, metadata version numbers +1
	constants.ActionAddMember: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Remove members: member, genkey, metadata version numbers +1
	constants.ActionRemoveMember: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Member reports genkey: only the member version number +1, the others unchanged
	constants.ActionMemberJoinGenkey: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer, false },
	},
	// Invite members without review: only the member version number +1, the others unchanged
	constants.ActionMemberInviteNoReview: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer, false },
	},
	// Add admins: only the metadata version number +1
	constants.ActionAddAdmin: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Remove admins: only the metadata version number +1
	constants.ActionRemoveAdmin: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Approve join requests: member, genkey, metadata version numbers +1
	constants.ActionAcceptJoinRequest: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Group owner / admin passive Genkey update: genkey, metadata version numbers +1
	constants.ActionGenkeyUpdate: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Disband group: member, genkey, metadata version numbers +1
	constants.ActionDisbandGroup: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Update member nickname: only the member version number +1
	constants.ActionUpdateNickname: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer + 1, true },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer, false },
	},
	// Update metadata: only the metadata version number +1
	constants.ActionUpdateMetadata: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
	// Change group owner request: all version numbers unchanged
	constants.ActionApplyOwner: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer, false },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer, false },
	},
	// Change group owner accepted: genkeyVer, metadataVer +1 (memberVer unchanged: the member list has no additions or removals, and role changes are synced through metadata)
	constants.ActionChangeOwner: {
		MemberVer:   func(current *modelGorm.Group) (int64, bool) { return current.MemberVer, false },
		GenkeyVer:   func(current *modelGorm.Group) (int64, bool) { return current.GenkeyVer + 1, true },
		MetadataVer: func(current *modelGorm.Group) (int64, bool) { return current.MetadataVer + 1, true },
	},
}

// CalculateAllVersions calculates all version numbers at once
// Order of return values: memberVer, genkeyVer, metadataVer
func CalculateAllVersions(action string, current *modelGorm.Group) (int64, int64, int64) {
	strategy, exists := versionStrategyMapping[action]
	if !exists {
		return current.MemberVer, current.GenkeyVer, current.MetadataVer
	}

	memberVer, _ := strategy.MemberVer(current)
	genkeyVer, _ := strategy.GenkeyVer(current)
	metadataVer, _ := strategy.MetadataVer(current)

	return memberVer, genkeyVer, metadataVer
}

// GetChangedVersions gets the list of version numbers that changed
// Returns all version change information that needs to be written to change_log
// Note: current should be the old version before the modification, and the function calculates the new version numbers automatically
func GetChangedVersions(action string, current *modelGorm.Group) []ChangedVersionInfo {
	strategy, exists := versionStrategyMapping[action]
	if !exists {
		return []ChangedVersionInfo{}
	}

	var changes []ChangedVersionInfo

	// Use the isChanged flag to decide whether it needs to be recorded
	if newVer, isChanged := strategy.MemberVer(current); isChanged {
		changes = append(changes, ChangedVersionInfo{
			ChangeType: constants.ChangeTypeMember,
			NewVer:     newVer, // use the calculated new version number
		})
	}

	if newVer, isChanged := strategy.GenkeyVer(current); isChanged {
		changes = append(changes, ChangedVersionInfo{
			ChangeType: constants.ChangeTypeGenkey,
			NewVer:     newVer, // use the calculated new version number
		})
	}

	if newVer, isChanged := strategy.MetadataVer(current); isChanged {
		changes = append(changes, ChangedVersionInfo{
			ChangeType: constants.ChangeTypeMetadata,
			NewVer:     newVer, // use the calculated new version number
		})
	}

	return changes
}

// ValidateVersionNumbers validates whether the version numbers match
// Returns the map of mismatched version numbers; empty means all match
func ValidateVersionNumbers(clientVer, serverVer struct{ MemberVer, GenkeyVer, MetadataVer int64 }) map[string]int64 {
	mismatchVersions := make(map[string]int64)

	if clientVer.MemberVer != serverVer.MemberVer {
		mismatchVersions[constants.VersionFieldMember] = serverVer.MemberVer
	}
	if clientVer.GenkeyVer != serverVer.GenkeyVer {
		mismatchVersions[constants.VersionFieldGenkey] = serverVer.GenkeyVer
	}
	if clientVer.MetadataVer != serverVer.MetadataVer {
		mismatchVersions[constants.VersionFieldMetadata] = serverVer.MetadataVer
	}

	return mismatchVersions
}
