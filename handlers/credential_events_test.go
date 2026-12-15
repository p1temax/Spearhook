package handlers

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"spearhook/models"
	"spearhook/utils"
)

func openCredentialEventTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if err := utils.InitEncryption("credential-event-test-key"); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "events.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRecordCredentialSubmissionGroupsAttemptAndKeepsHistory(t *testing.T) {
	db := openCredentialEventTestDB(t)

	first, err := recordCredentialSubmission(db, credentialSubmissionInput{
		ProjectID: 1, SubmissionID: "sub-1", EventID: "evt-1", Stage: "credentials",
		Fields:    map[string]any{"username": "E123456", "password": "Passw0rd!"},
		IPAddress: "203.0.113.10", Source: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.AccountID == nil {
		t.Fatal("first event should be attached to an account")
	}

	if _, err := recordCredentialSubmission(db, credentialSubmissionInput{
		ProjectID: 1, SubmissionID: "sub-1", EventID: "evt-2", Stage: "captcha",
		Fields:    map[string]any{"username": "E123456", "password": "Passw0rd!", "captchavalue": "654321"},
		IPAddress: "203.0.113.10", Source: "direct",
	}); err != nil {
		t.Fatal(err)
	}

	var eventCount, accountCount, attemptCount int64
	db.Model(&models.CredentialSubmissionEvent{}).Count(&eventCount)
	db.Model(&models.CredentialAccount{}).Count(&accountCount)
	db.Model(&models.CredentialAttempt{}).Count(&attemptCount)
	if eventCount != 2 || accountCount != 1 || attemptCount != 1 {
		t.Fatalf("events=%d accounts=%d attempts=%d, want 2/1/1", eventCount, accountCount, attemptCount)
	}

	var account models.CredentialAccount
	if err := db.First(&account, *first.AccountID).Error; err != nil {
		t.Fatal(err)
	}
	if account.UsernameKey != "e123456" || account.EventCount != 2 || account.AttemptCount != 1 {
		t.Fatalf("unexpected account projection: %+v", account)
	}

	var attempt models.CredentialAttempt
	if err := db.Where("submission_id = ?", "sub-1").First(&attempt).Error; err != nil {
		t.Fatal(err)
	}
	if attempt.Status != "completed" {
		t.Fatalf("attempt status = %q, want completed", attempt.Status)
	}
}

func TestRecordCredentialSubmissionIsIdempotentByEventID(t *testing.T) {
	db := openCredentialEventTestDB(t)
	for range 2 {
		if _, err := recordCredentialSubmission(db, credentialSubmissionInput{
			ProjectID: 2, SubmissionID: "sub-2", EventID: "evt-same",
			Fields:    map[string]any{"username": "alice", "password": "x"},
			IPAddress: "198.51.100.7",
		}); err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	db.Model(&models.CredentialSubmissionEvent{}).Count(&count)
	if count != 1 {
		t.Fatalf("events = %d, want 1", count)
	}
}

func TestRecordCredentialSubmissionEmptyUsernameKeepsEvent(t *testing.T) {
	db := openCredentialEventTestDB(t)
	event, err := recordCredentialSubmission(db, credentialSubmissionInput{
		ProjectID: 3, SubmissionID: "sub-3", EventID: "evt-3",
		Fields: map[string]any{"username": "", "password": "x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if event.AccountID != nil {
		t.Fatal("empty username must not create an account")
	}
	var count int64
	db.Model(&models.CredentialSubmissionEvent{}).Count(&count)
	if count != 1 {
		t.Fatalf("events = %d, want 1", count)
	}
}
