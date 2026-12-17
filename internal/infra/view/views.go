package view

import (
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/gorm"
)

// CreateUserLeftGroupsView creates / updates the view of groups the user has left
// This view is used to quickly query the groups the user has left and not rejoined
func CreateUserLeftGroupsView(db *gorm.DB) {
	viewName := constants.ViewNameUserLeftGroups

	// Drop the old view first (if it exists), to make sure the view definition is up to date
	dropViewSQL := fmt.Sprintf("DROP VIEW IF EXISTS %s;", viewName)
	if err := db.Exec(dropViewSQL).Error; err != nil {
		log.Errorf(constants.DBViewCreationFailed, viewName, log.SafeErr(err))
		return
	}

	// Create the new view
	// Logic: find the last leave record that has no rejoin after it
	createViewSQL := fmt.Sprintf(`
		CREATE VIEW %s AS
		WITH last_left AS (
			SELECT 
				group_id,
				member_pubkey,
				MAX(left_ver) AS max_left_ver
			FROM %s
			WHERE left_ver IS NOT NULL
			GROUP BY group_id, member_pubkey
		)
		SELECT 
			gm.group_id,
			gm.member_pubkey,
			ll.max_left_ver AS left_ver,
			gm.left_at,
			gm.left_info
		FROM last_left ll
		JOIN %s gm 
		  ON gm.group_id = ll.group_id
		 AND gm.member_pubkey = ll.member_pubkey
		 AND gm.left_ver = ll.max_left_ver
		WHERE NOT EXISTS (
			SELECT 1
			FROM %s g2
			WHERE g2.group_id = ll.group_id
			  AND g2.member_pubkey = ll.member_pubkey
			  AND g2.join_ver > ll.max_left_ver
		);
	`, viewName,
		constants.TableNameGroupMembers,
		constants.TableNameGroupMembers,
		constants.TableNameGroupMembers)

	if err := db.Exec(createViewSQL).Error; err != nil {
		log.Errorf(constants.DBViewCreationFailed, viewName, log.SafeErr(err))
		return
	}

	log.Debugf(constants.DBViewCreated, viewName)
}
