package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"spearhook/audit"
	"spearhook/config"
	"spearhook/models"
	"spearhook/platform/ipguard"
	"spearhook/utils"
)

type ipBlacklistPayload struct {
	IPAddress    string `json:"ip_address"`
	Reason       string `json:"reason"`
	Enabled      *bool  `json:"enabled"`
	CredentialID *uint  `json:"credential_id"`
	Force        bool   `json:"force"`
}

func normalizeBlacklistIP(value string) (string, error) {
	return ipguard.Normalize(value)
}

func isIPBlacklisted(db *gorm.DB, ipAddress string) bool {
	return ipguard.IsBlacklisted(db, ipAddress)
}

func blacklistCandidate(raw string) (string, netip.Prefix, error) {
	normalized, err := ipguard.Normalize(raw)
	if err != nil {
		return "", netip.Prefix{}, err
	}
	prefix, err := ipguard.CandidatePrefix(normalized)
	if err != nil {
		return "", netip.Prefix{}, err
	}
	if ipguard.IsReservedOrPrivate(prefix) {
		return "", netip.Prefix{}, errors.New("private and reserved addresses cannot be blocked")
	}
	return normalized, prefix, nil
}

func findBlacklistOverlap(db *gorm.DB, candidate netip.Prefix, excludeID uint) *models.IPBlacklist {
	var entries []models.IPBlacklist
	if err := db.Find(&entries).Error; err != nil {
		return nil
	}
	for i := range entries {
		if entries[i].ID == excludeID {
			continue
		}
		prefix, err := ipguard.CandidatePrefix(entries[i].IPAddress)
		if err != nil {
			continue
		}
		if candidate.Overlaps(prefix) {
			return &entries[i]
		}
	}
	return nil
}

func blacklistTouchesSelf(c *gin.Context, db *gorm.DB, candidate netip.Prefix) bool {
	addrs := ipguard.LocalAddresses()
	if ip, err := netip.ParseAddr(strings.TrimSpace(c.ClientIP())); err == nil {
		addrs = append(addrs, ip.Unmap())
	}
	var agentIPs []string
	if err := db.Model(&models.Agent{}).Where("ip_address <> ''").Pluck("ip_address", &agentIPs).Error; err == nil {
		for _, raw := range agentIPs {
			if addr, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil {
				addrs = append(addrs, addr.Unmap())
			}
		}
	}
	for _, addr := range addrs {
		if candidate.Contains(addr) {
			return true
		}
	}
	return false
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique") || strings.Contains(message, "constraint failed")
}

func GetIPBlacklist(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var entries []models.IPBlacklist

	if err := scopeByOwner(db, user).Order("created_at DESC").Find(&entries).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve IP blacklist"})
		return
	}

	c.JSON(http.StatusOK, entries)
}

func GetIPBlacklistEntry(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	id := c.Param("id")
	var entry models.IPBlacklist

	if err := scopeByOwner(db, user).First(&entry, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "IP blacklist entry not found"})
		return
	}

	c.JSON(http.StatusOK, entry)
}

func CreateIPBlacklistEntry(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	var payload ipBlacklistPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	if payload.Force && !user.Role.IsAdmin() {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only administrators can force a self-block"})
		return
	}

	db := config.GetDB()
	var ipAddress string
	if payload.CredentialID != nil && *payload.CredentialID != 0 {
		var credential models.Credential
		credQuery := db.Model(&models.Credential{}).Where("id = ?", *payload.CredentialID)
		if !user.Role.IsAdmin() {
			credQuery = credQuery.Where(
				"project_id IN (?)",
				db.Model(&models.Project{}).Select("id").Where("created_by = ?", user.ID),
			)
		}
		if err := credQuery.First(&credential).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Credential not found or not accessible"})
			return
		}

		credentialIP, err := normalizeBlacklistIP(credential.IPAddress)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Credential has no valid IP address"})
			return
		}
		ipAddress = credentialIP
		if strings.TrimSpace(payload.IPAddress) != "" {
			requestedIP, err := normalizeBlacklistIP(payload.IPAddress)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if requestedIP != credentialIP {
				c.JSON(http.StatusBadRequest, gin.H{"error": "IP must match the credential source IP"})
				return
			}
			ipAddress = requestedIP
		}
	} else {
		if strings.TrimSpace(payload.IPAddress) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ip_address is required"})
			return
		}
		ipAddress = payload.IPAddress
	}

	normalized, prefix, err := blacklistCandidate(ipAddress)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if blacklistTouchesSelf(c, db, prefix) && !payload.Force {
		c.JSON(http.StatusForbidden, gin.H{"error": "Refusing to block the current user, server, or an agent IP"})
		return
	}
	if existing := findBlacklistOverlap(db, prefix, 0); existing != nil {
		c.JSON(http.StatusConflict, gin.H{
			"error":    "IP or CIDR overlaps an existing blacklist entry",
			"entry_id": existing.ID,
			"ip":       existing.IPAddress,
		})
		return
	}

	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}

	reason := strings.TrimSpace(payload.Reason)
	if reason == "" {
		if payload.CredentialID != nil && *payload.CredentialID != 0 {
			reason = "Blocked from captured credential"
		} else {
			reason = "Manually added"
		}
	}

	entry := models.IPBlacklist{
		IPAddress: normalized,
		Reason:    reason,
		Enabled:   enabled,
		CreatedBy: user.ID,
	}

	if err := db.Create(&entry).Error; err != nil {
		if isUniqueConstraintError(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "IP or CIDR is already blacklisted"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create IP blacklist entry"})
		return
	}

	// GORM applies the model's `default:true` tag to a zero-value bool even
	// when the caller explicitly asks for a disabled entry.
	if !enabled {
		if err := db.Model(&entry).Update("enabled", false).Error; err != nil {
			_ = db.Delete(&entry).Error
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create IP blacklist entry"})
			return
		}
		entry.Enabled = false
	}

	if entry.Enabled {
		if err := utils.ApplyHostIPBlock(entry.IPAddress); err != nil {
			_ = db.Delete(&entry).Error
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to apply host firewall rule: " + err.Error()})
			return
		}
	}

	audit.RecordAudit(db, audit.AuditEntry{
		ActorID: &user.ID, ActorName: user.Username, Action: "ip_blacklist_create",
		ResourceType: "ip_blacklist", ResourceID: fmt.Sprint(entry.ID),
		Method: c.Request.Method, Path: c.Request.URL.Path, StatusCode: http.StatusCreated,
		Summary: "blocked " + entry.IPAddress, ClientIP: c.ClientIP(),
	})
	c.JSON(http.StatusCreated, entry)
}

func UpdateIPBlacklistEntry(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	id := c.Param("id")

	var entry models.IPBlacklist
	if err := scopeByOwner(db, user).First(&entry, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "IP blacklist entry not found"})
		return
	}
	previousEntry := entry
	ownerID := entry.CreatedBy

	var payload ipBlacklistPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	if payload.Force && !user.Role.IsAdmin() {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only administrators can force a self-block"})
		return
	}

	// IP address is immutable after creation; only reason/enabled can change.
	entry.Reason = strings.TrimSpace(payload.Reason)
	if payload.Enabled != nil {
		entry.Enabled = *payload.Enabled
	}
	entry.CreatedBy = ownerID
	entry.IPAddress = previousEntry.IPAddress

	if entry.Enabled && !previousEntry.Enabled {
		normalized, prefix, err := blacklistCandidate(entry.IPAddress)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if blacklistTouchesSelf(c, db, prefix) && !payload.Force {
			c.JSON(http.StatusForbidden, gin.H{"error": "Refusing to block the current user, server, or an agent IP"})
			return
		}
		if existing := findBlacklistOverlap(db, prefix, entry.ID); existing != nil {
			c.JSON(http.StatusConflict, gin.H{
				"error":    "IP or CIDR overlaps an existing blacklist entry",
				"entry_id": existing.ID,
			})
			return
		}
		entry.IPAddress = normalized
		if err := utils.ApplyHostIPBlock(entry.IPAddress); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to apply host firewall rule: " + err.Error()})
			return
		}
	}

	if err := db.Save(&entry).Error; err != nil {
		if entry.Enabled && !previousEntry.Enabled {
			_ = utils.RemoveHostIPBlock(entry.IPAddress)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update IP blacklist entry"})
		return
	}

	if previousEntry.Enabled && !entry.Enabled {
		if err := utils.RemoveHostIPBlock(previousEntry.IPAddress); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Updated database, but failed to remove host firewall rule: " + err.Error()})
			return
		}
	}

	c.JSON(http.StatusOK, entry)
}

func DeleteIPBlacklistEntry(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	id := c.Param("id")

	var entry models.IPBlacklist
	if err := scopeByOwner(db, user).First(&entry, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "IP blacklist entry not found"})
		return
	}

	if entry.Enabled {
		if err := utils.RemoveHostIPBlock(entry.IPAddress); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove host firewall rule: " + err.Error()})
			return
		}
	}

	if err := db.Delete(&entry).Error; err != nil {
		if entry.Enabled {
			_ = utils.ApplyHostIPBlock(entry.IPAddress)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete IP blacklist entry"})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}

func SyncEnabledIPBlacklistToHostFirewall(db *gorm.DB) error {
	var entries []models.IPBlacklist
	if err := db.Where("enabled = ?", true).Find(&entries).Error; err != nil {
		return err
	}

	for _, entry := range entries {
		if err := utils.ApplyHostIPBlock(entry.IPAddress); err != nil {
			return err
		}
	}

	return nil
}
