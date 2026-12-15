package chattools

import (
	"fmt"
	"testing"

	"spearhook/models"
)

func TestCreateProjectBindsQrRelay(t *testing.T) {
	db := newTestDB(t)
	owner := mustCreate(t, db, &models.User{Username: "qr-owner", Password: "x", Role: models.UserRoleOperator})
	other := mustCreate(t, db, &models.User{Username: "qr-other", Password: "x", Role: models.UserRoleOperator})

	page := mustCreate(t, db, &models.PhishingPage{
		Name:      "qr-page",
		URL:       "https://example.com/qr",
		Html:      `<html><body>{{QR_RELAY_IMG}}{{QR_RELAY_URL}}</body></html>`,
		CreatedBy: owner.ID,
	})
	relay := mustCreate(t, db, &models.QrRelay{
		Name:      "test-relay",
		Slug:      "qr-bind-relay",
		TokenHash: "hash",
		Enabled:   true,
		CreatedBy: owner.ID,
	})

	res := Execute(operatorExec(*owner), "create_project", fmt.Sprintf(
		`{"name":"qr-bind-demo","phishing_page_id":%d,"qr_relay_id":%d,"run_mode":"local"}`,
		page.ID, relay.ID,
	))
	if !res.OK {
		t.Fatalf("create_project failed: %+v", res)
	}

	var project models.Project
	if err := db.Where("name = ?", "qr-bind-demo").First(&project).Error; err != nil {
		t.Fatal(err)
	}
	if project.QrRelayID == nil || *project.QrRelayID != relay.ID {
		t.Fatalf("project qr_relay_id = %v, want %d", project.QrRelayID, relay.ID)
	}

	otherRelay := mustCreate(t, db, &models.QrRelay{
		Name:      "other-relay",
		Slug:      "qr-bind-other",
		TokenHash: "hash",
		Enabled:   true,
		CreatedBy: other.ID,
	})
	res = Execute(operatorExec(*owner), "create_project", fmt.Sprintf(
		`{"name":"qr-bind-denied","phishing_page_id":%d,"qr_relay_id":%d,"run_mode":"local"}`,
		page.ID, otherRelay.ID,
	))
	if res.OK {
		t.Fatal("operator must not bind another operator's QR relay")
	}
}

func TestCreateProjectPortValidation(t *testing.T) {
	db := newTestDB(t)
	owner := mustCreate(t, db, &models.User{Username: "port-owner", Password: "x", Role: models.UserRoleOperator})
	page := mustCreate(t, db, &models.PhishingPage{
		Name:      "port-page",
		URL:       "https://example.com/login",
		Html:      `<form action="{{SUBMIT_URL}}"><input name="username"><input type="password" name="password"></form>`,
		CreatedBy: owner.ID,
	})

	res := Execute(operatorExec(*owner), "create_project", fmt.Sprintf(
		`{"name":"custom-port-demo","phishing_page_id":%d,"run_mode":"local","port":9090}`,
		page.ID,
	))
	if !res.OK {
		t.Fatalf("create_project with port 9090 failed: %+v", res)
	}
	var project models.Project
	if err := db.Where("name = ?", "custom-port-demo").First(&project).Error; err != nil {
		t.Fatal(err)
	}
	if project.Port != 9090 {
		t.Fatalf("project port = %d, want 9090", project.Port)
	}

	for _, badPort := range []int{0, 6000, 65536} {
		res = Execute(operatorExec(*owner), "create_project", fmt.Sprintf(
			`{"name":"bad-port-%d","phishing_page_id":%d,"run_mode":"local","port":%d}`,
			badPort, page.ID, badPort,
		))
		if res.OK {
			t.Fatalf("port %d should be rejected", badPort)
		}
	}
}
