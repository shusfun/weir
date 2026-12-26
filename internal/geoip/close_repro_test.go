package geoip

import (
	"testing"
)

func TestGeoIPCloseReleasesAndStopsBackground(t *testing.T) {
	db := OpenBackground(t.TempDir())
	if err := db.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	var nilDB *DB
	if err := nilDB.Close(); err != nil {
		t.Fatalf("nil Close failed: %v", err)
	}
}
