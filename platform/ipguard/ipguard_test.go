package ipguard

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"spearhook/models"
)

func openGuardTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "guard.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.IPBlacklist{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		" 203.0.113.9 ":  "203.0.113.9",
		"203.0.113.9/24": "203.0.113.0/24",
		"2001:db8::1":    "2001:db8::1",
		"2001:db8::1/64": "2001:db8::/64",
	}
	for in, want := range cases {
		got, err := Normalize(in)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReservedAndPrivateRejected(t *testing.T) {
	for _, raw := range []string{
		"10.0.0.1", "172.16.0.1", "192.168.1.1", "127.0.0.1",
		"169.254.1.1", "224.0.0.1", "0.0.0.0", "fc00::1", "::1",
		"fe80::1", "ff02::1", "0.0.0.0/0", "10.0.0.0/8",
		"192.168.0.0/16", "fc00::/7",
	} {
		prefix, err := CandidatePrefix(raw)
		if err != nil {
			t.Fatalf("CandidatePrefix(%q): %v", raw, err)
		}
		if !IsReservedOrPrivate(prefix) {
			t.Fatalf("expected %q to be reserved/private", raw)
		}
	}

	for _, raw := range []string{"203.0.113.10", "198.51.100.0/24", "2001:db8::1"} {
		prefix, err := CandidatePrefix(raw)
		if err != nil {
			t.Fatal(err)
		}
		if IsReservedOrPrivate(prefix) {
			t.Fatalf("expected %q to be public", raw)
		}
	}
}

func TestIsBlacklistedExactCIDRAndDisabled(t *testing.T) {
	db := openGuardTestDB(t)
	rows := []models.IPBlacklist{
		{IPAddress: "203.0.113.10", Enabled: true},
		{IPAddress: "198.51.100.0/24", Enabled: true},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	disabled := models.IPBlacklist{IPAddress: "192.0.2.10", Enabled: true}
	if err := db.Create(&disabled).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&disabled).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	if !IsBlacklisted(db, "203.0.113.10") {
		t.Fatal("exact IP should be blocked")
	}
	if !IsBlacklisted(db, "198.51.100.42") {
		t.Fatal("CIDR IP should be blocked")
	}
	if IsBlacklisted(db, "192.0.2.10") {
		t.Fatal("disabled entry must not block")
	}
	if IsBlacklisted(db, "203.0.113.11") {
		t.Fatal("unrelated IP must not be blocked")
	}
}
