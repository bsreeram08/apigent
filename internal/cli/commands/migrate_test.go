package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bsreeram08/apigent/internal/brand"
)

func TestMigrationMovesLegacyLocationsAndKeepsData(t *testing.T) {
	home := t.TempDir()
	legacyDB := filepath.Join(brand.LegacyDataDir(home), "gurl.db")
	if err := os.MkdirAll(legacyDB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brand.LegacyDataDir(home), ".secret-key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(brand.LegacyConfigDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	// The new config dir already exists, so config must be left alone.
	if err := os.MkdirAll(brand.NewConfigDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	projRoot := t.TempDir()
	legacyProj := filepath.Join(projRoot, ".gurl")
	if err := os.Mkdir(legacyProj, 0o755); err != nil {
		t.Fatal(err)
	}

	steps := planMigration(home, legacyProj)
	got := map[string]string{}
	for _, s := range steps {
		got[s.What] = s.Status
	}
	want := map[string]string{"data": "move", "config": "destination-exists", "plugins": "nothing-to-move", "project": "move"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("plan %s = %q, want %q", k, got[k], v)
		}
	}

	if err := applyMigration(steps); err != nil {
		t.Fatal(err)
	}
	if brand.DataDir(home) != brand.NewDataDir(home) {
		t.Fatalf("data dir should now be the new one")
	}
	// The moved gurl.db and secret key are found in the new location.
	if got := brand.DBPath(brand.DataDir(home)); got != filepath.Join(brand.NewDataDir(home), "gurl.db") {
		t.Fatalf("db path after migrate = %s", got)
	}
	if _, err := os.Stat(filepath.Join(brand.NewDataDir(home), ".secret-key")); err != nil {
		t.Fatalf("secret key should move with the data: %v", err)
	}
	if !pathExists(brand.LegacyConfigDir(home)) {
		t.Fatal("config with an existing destination must not move")
	}
	if !pathExists(filepath.Join(projRoot, ".apigent")) || pathExists(legacyProj) {
		t.Fatal("project .gurl should be renamed to .apigent")
	}
}

func TestMigrationIgnoresProjectAlreadyOnNewName(t *testing.T) {
	for _, s := range planMigration(t.TempDir(), filepath.Join(t.TempDir(), ".apigent")) {
		if s.What == "project" {
			t.Fatalf("a .apigent project needs no step, got %+v", s)
		}
	}
}

// A gurl binary replaced in place by an old `gurl update` keeps the name
// gurl; migrate renames it to apigent and leaves gurl as a link.
func TestMigrationRenamesLegacyBinaryAndKeepsLink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var -> /private/var
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, brand.LegacyName)
	if err := os.WriteFile(legacy, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	step := planBinaryMigration(legacy)
	if step.Status != "move" || step.From != legacy || step.To != filepath.Join(dir, brand.Name) {
		t.Fatalf("unexpected plan: %+v", step)
	}
	steps := []migrationStep{step}
	if err := applyMigration(steps); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if steps[0].Status != "moved" {
		t.Fatalf("status = %q, want moved", steps[0].Status)
	}
	var target string
	if info, err := os.Lstat(filepath.Join(dir, brand.Name)); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("%s should be the binary: %v", brand.Name, err)
	}
	target, err = os.Readlink(legacy)
	if err != nil || target != brand.Name {
		t.Fatalf("%s should link to %s, got %q (%v)", brand.LegacyName, brand.Name, target, err)
	}

	// Run again through the link: nothing left to move.
	if again := planBinaryMigration(legacy); again.Status != "nothing-to-move" {
		t.Fatalf("second plan through the link = %+v, want nothing-to-move", again)
	}
}

func TestMigrationLeavesOtherBinariesAlone(t *testing.T) {
	dir := t.TempDir()
	cellar := filepath.Join(dir, "Cellar", "gurl", "0.8.1", "bin")
	if err := os.MkdirAll(cellar, 0o755); err != nil {
		t.Fatal(err)
	}
	brewed := filepath.Join(cellar, brand.LegacyName)
	if err := os.WriteFile(brewed, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if s := planBinaryMigration(brewed); s.Status != "managed-by-homebrew" {
		t.Fatalf("Homebrew binary: %+v, want managed-by-homebrew", s)
	}

	both := t.TempDir()
	for _, n := range []string{brand.LegacyName, brand.Name} {
		if err := os.WriteFile(filepath.Join(both, n), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if s := planBinaryMigration(filepath.Join(both, brand.LegacyName)); s.Status != "destination-exists" {
		t.Fatalf("existing apigent: %+v, want destination-exists", s)
	}

	if s := planBinaryMigration(filepath.Join(both, brand.Name)); s.Status != "nothing-to-move" {
		t.Fatalf("binary already named %s: %+v, want nothing-to-move", brand.Name, s)
	}
}
