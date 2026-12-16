package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"gorm.io/gorm"
	"spearhook/models"
	"spearhook/utils"
)

// CredentialSubmissionInput is the shared payload for recording a credential
// submission event and updating the account/attempt projections.
type CredentialSubmissionInput struct {
	ProjectID    uint
	SubmissionID string
	EventID      string
	Stage        string
	Fields       map[string]any
	IPAddress    string
	IPLocation   string
	UserAgent    string
	Referer      string
	Source       string
	ContentType  string
	CreatedAt    time.Time
}

func randomCredentialToken(prefix string) string {
	token, err := GenerateURLToken(prefix, 12)
	if err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return token
}

func stringField(fields map[string]any, key string) string {
	if fields == nil {
		return ""
	}
	value, ok := fields[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

// NormalizeSubmittedIP extracts the first valid IP from a user-supplied value.
func NormalizeSubmittedIP(value string) string {
	for _, part := range strings.Split(value, ",") {
		candidate := strings.TrimSpace(strings.Trim(part, `"'`))
		if candidate == "" {
			continue
		}

		host := candidate
		if parsedHost, _, err := net.SplitHostPort(candidate); err == nil {
			host = parsedHost
		}
		host = strings.Trim(host, "[]")

		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}

	return ""
}

// RecordCredentialSubmission stores an immutable submission event and updates
// the account/attempt projection inside one transaction.
func RecordCredentialSubmission(db *gorm.DB, in CredentialSubmissionInput) (*models.CredentialSubmissionEvent, error) {
	if db == nil {
		return nil, errors.New("database is not initialized")
	}
	if in.EventID == "" {
		in.EventID = randomCredentialToken("evt_")
	}
	if in.SubmissionID == "" {
		in.SubmissionID = randomCredentialToken("sub_")
	}
	if in.Source == "" {
		in.Source = "direct"
	}
	username := stringField(in.Fields, "username")
	captcha := stringField(in.Fields, "captchavalue")
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		if captcha != "" {
			stage = "captcha"
		} else {
			stage = "credentials"
		}
	}
	usernameKey := strings.ToLower(strings.TrimSpace(username))

	payload, err := json.Marshal(in.Fields)
	if err != nil {
		return nil, err
	}
	encrypted, err := utils.Encrypt(string(payload))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	now := time.Now()
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}

	var event models.CredentialSubmissionEvent
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing models.CredentialSubmissionEvent
		if err := tx.Where("event_id = ?", in.EventID).First(&existing).Error; err == nil {
			event = existing
			return nil
		}

		var account *models.CredentialAccount
		if usernameKey != "" {
			var current models.CredentialAccount
			err := tx.Where("project_id = ? AND username_key = ?", in.ProjectID, usernameKey).First(&current).Error
			switch {
			case err == nil:
				account = &current
			case errors.Is(err, gorm.ErrRecordNotFound):
				current = models.CredentialAccount{
					ProjectID: in.ProjectID, UsernameKey: usernameKey, UsernameRaw: username,
					FirstSeenAt: now, LastSeenAt: now,
				}
				if err := tx.Create(&current).Error; err != nil {
					return err
				}
				account = &current
			default:
				return err
			}
		}

		var attempt models.CredentialAttempt
		newAttempt := false
		if in.SubmissionID != "" {
			err := tx.Where("submission_id = ?", in.SubmissionID).First(&attempt).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				status := "partial"
				if captcha != "" {
					status = "completed"
				}
				attempt = models.CredentialAttempt{
					ProjectID: in.ProjectID, SubmissionID: in.SubmissionID,
					StartedAt: now, LastEventAt: now, Status: status,
					IPAddress: in.IPAddress, UserAgent: in.UserAgent,
				}
				if account != nil {
					attempt.AccountID = &account.ID
				}
				if err := tx.Create(&attempt).Error; err != nil {
					return err
				}
				newAttempt = true
			} else if err != nil {
				return err
			} else {
				updates := map[string]any{"last_event_at": now}
				if captcha != "" {
					updates["status"] = "completed"
				}
				if attempt.AccountID == nil && account != nil {
					updates["account_id"] = account.ID
				}
				if err := tx.Model(&attempt).Updates(updates).Error; err != nil {
					return err
				}
			}
		}

		var accountID *uint
		if account != nil {
			accountID = &account.ID
		}
		event = models.CredentialSubmissionEvent{
			EventID: in.EventID, SubmissionID: in.SubmissionID, ProjectID: in.ProjectID,
			AccountID: accountID, UsernameKey: usernameKey, Stage: stage,
			PayloadEnc: encrypted, PayloadHash: hex.EncodeToString(sum[:]),
			ContentType: in.ContentType, IPAddress: in.IPAddress, IPLocation: in.IPLocation,
			UserAgent: in.UserAgent, Referer: in.Referer, Source: in.Source,
			SchemaVersion: 1, CreatedAt: in.CreatedAt,
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}

		if account != nil {
			updates := map[string]any{
				"username_raw":    username,
				"last_seen_at":    now,
				"latest_event_id": in.EventID,
				"latest_ip":       in.IPAddress,
				"event_count":     gorm.Expr("event_count + 1"),
			}
			if newAttempt {
				updates["attempt_count"] = gorm.Expr("attempt_count + 1")
			}
			if err := tx.Model(account).Updates(updates).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &event, nil
}
