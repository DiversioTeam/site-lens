package storage

import (
	"github.com/DiversioTeam/site-lens/pkg/seo"
	"testing"
)

func TestProviderPolicyUnavailableOnLegacySchema(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveProviderPolicy(1, seo.ProviderPolicySnapshot{RegistryVersion: "v", AsOf: "2026-12-10", RegistryHash: "other", Registry: seo.ProviderRegistry()}); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
	if _, err := db.Conn().Exec("DROP TABLE provider_policies"); err != nil {
		t.Fatal(err)
	}
	snap, err := db.ProviderPolicy(1)
	if err != nil || snap != nil {
		t.Fatalf("legacy snapshot %+v %v", snap, err)
	}
}
