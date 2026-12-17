package db_data

import (
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/gorm"
)

// Initialize initializes all base data
func Initialize(tx *gorm.DB) error {
	log.Debug("initializing base data")

	// Initialize permission data
	if err := initializeRoleDef(tx); err != nil {
		return fmt.Errorf("failed to initialize role_defs: %w", err)
	}

	log.Debug("base data initialized")
	return nil
}

// initializeRoleDef initializes the role definition data
func initializeRoleDef(tx *gorm.DB) error {
	log.Debug("initializing role_defs")

	table := modelGorm.RoleDef{}

	// Check whether role data already exists
	var dataCount int64
	if err := tx.Model(&table).Count(&dataCount).Error; err != nil {
		return fmt.Errorf("failed to count %s: %w", table.TableName(), err)
	}

	if dataCount > 0 {
		log.Debug("role_defs already initialized")
		return nil
	}

	// Create the initial role definition data
	list := []modelGorm.RoleDef{
		{
			ID:       1,
			RoleID:   constants.RoleAdmin,
			RoleName: constants.RoleAdminName,
			Priority: 2,
		},
		{
			ID:       2,
			RoleID:   constants.RoleOwner,
			RoleName: constants.RoleOwnerName,
			Priority: 1,
		},
	}

	for _, item := range list {
		if err := tx.Create(&item).Error; err != nil {
			return fmt.Errorf("failed to create role %s: %w", item.RoleName, err)
		}
		log.Debugf("created role %s (RoleID: %d, Priority: %d)", item.RoleName, item.RoleID, item.Priority)
	}

	log.Infof("role_defs initialized with %d roles", len(list))
	return nil
}
