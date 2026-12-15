package handlers

import (
	"gorm.io/gorm"
	"spearhook/models"
)

// RecoverInterruptedJobs marks work that was active when the previous process
// exited. Operators can retry from the UI instead of the status hanging forever.
func RecoverInterruptedJobs(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if err := db.Model(&models.MailCampaign{}).
		Where("status = ?", models.MailCampaignStatusSending).
		Update("status", models.MailCampaignStatusFailed).Error; err != nil {
		return err
	}
	return db.Model(&models.Project{}).
		Where("build_status = ?", models.BuildStatusBuilding).
		Updates(map[string]any{
			"build_status": models.BuildStatusFailed,
			"task_id":      "",
		}).Error
}
