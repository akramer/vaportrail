package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"vaportrail/internal/db"
	"vaportrail/internal/scheduler"
)

type failingGetTargetsStore struct {
	db.Store
	getErr    error
	addCalled bool
}

func (s *failingGetTargetsStore) GetTargets() ([]db.Target, error) {
	return nil, s.getErr
}

func (s *failingGetTargetsStore) AddTarget(t *db.Target) (int64, error) {
	s.addCalled = true
	return 0, nil
}

func TestEnsureSampleTarget_EmptyDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	dbConn, err := db.New(dbPath)
	if err != nil {
		t.Fatalf("db.New() error = %v", err)
	}
	defer dbConn.Close()

	if err := ensureSampleTarget(dbConn); err != nil {
		t.Fatalf("ensureSampleTarget() error = %v", err)
	}

	targets, err := dbConn.GetTargets()
	if err != nil {
		t.Fatalf("GetTargets() error = %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}

	got := targets[0]
	if got.Name != "Google" {
		t.Errorf("expected target name %q, got %q", "Google", got.Name)
	}
	if got.Address != "google.com" {
		t.Errorf("expected target address %q, got %q", "google.com", got.Address)
	}
	if got.ProbeType != "ping" {
		t.Errorf("expected probe type %q, got %q", "ping", got.ProbeType)
	}

	policies, err := scheduler.GetRetentionPolicies(got)
	if err != nil {
		t.Fatalf("GetRetentionPolicies() error = %v", err)
	}
	if err := scheduler.ValidateRetentionPolicies(policies); err != nil {
		t.Fatalf("ValidateRetentionPolicies() error = %v", err)
	}
	wantPolicies := scheduler.DefaultPolicies()
	if !reflect.DeepEqual(policies, wantPolicies) {
		t.Errorf("expected default policies %+v, got %+v", wantPolicies, policies)
	}
}

func TestEnsureSampleTarget_ExistingTargets(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	dbConn, err := db.New(dbPath)
	if err != nil {
		t.Fatalf("db.New() error = %v", err)
	}
	defer dbConn.Close()

	_, err = dbConn.AddTarget(&db.Target{
		Name:              "Cloudflare",
		Address:           "1.1.1.1",
		ProbeType:         "dns",
		RetentionPolicies: scheduler.DefaultPoliciesJSON(),
	})
	if err != nil {
		t.Fatalf("AddTarget() error = %v", err)
	}

	if err := ensureSampleTarget(dbConn); err != nil {
		t.Fatalf("ensureSampleTarget() error = %v", err)
	}

	targets, err := dbConn.GetTargets()
	if err != nil {
		t.Fatalf("GetTargets() error = %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}
	if targets[0].Name != "Cloudflare" {
		t.Errorf("expected existing target %q, got %q", "Cloudflare", targets[0].Name)
	}
}

func TestEnsureSampleTarget_GetTargetsError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	store := &failingGetTargetsStore{getErr: wantErr}

	err := ensureSampleTarget(store)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected error wrapping %v, got %v", wantErr, err)
	}
	if store.addCalled {
		t.Errorf("AddTarget should not be called when GetTargets fails")
	}
}
