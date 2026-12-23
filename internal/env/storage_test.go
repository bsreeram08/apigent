package env

import (
	"path/filepath"
	"testing"

	"github.com/bsreeram08/apigent/internal/secrets"
	"github.com/bsreeram08/apigent/internal/storage"
)

// persistTestStore records what PersistVariables saves; the rest of Store
// comes from the embedded MemoryStore.
type persistTestStore struct {
	MemoryStore
	env       *Environment
	saved     *Environment
	activeEnv string
}

func (s *persistTestStore) GetEnvByName(name string) (*Environment, error) {
	return s.env, nil
}

func (s *persistTestStore) SaveEnv(env *Environment) error {
	s.saved = env
	return nil
}

func (s *persistTestStore) GetActiveEnv() (string, error) {
	return s.activeEnv, nil
}

func TestPersistVariablesClonesEnvBeforeSavingDirtyVars(t *testing.T) {
	original := &Environment{
		ID:         "env-beta",
		Name:       "beta",
		Variables:  map[string]string{"API_KEY": "plain-secret", "baseUrl": "https://api.example.com"},
		SecretKeys: map[string]bool{"API_KEY": true},
	}
	store := &persistTestStore{env: original}

	persisted, err := PersistVariables(store, "beta", map[string]string{
		"orderId": "ord_123",
		"token":   "tok_456",
	})
	if err != nil {
		t.Fatalf("PersistVariables returned error: %v", err)
	}

	if store.saved == nil {
		t.Fatal("expected environment to be saved")
	}
	if store.saved == original {
		t.Fatal("expected PersistVariables to save a clone, not the retrieved environment pointer")
	}
	if original.Variables["orderId"] != "" || original.Variables["token"] != "" {
		t.Fatalf("expected original environment to remain unmutated, got %+v", original.Variables)
	}
	if original.Variables["API_KEY"] != "plain-secret" {
		t.Fatalf("expected original secret value to remain plaintext, got %q", original.Variables["API_KEY"])
	}
	if store.saved.Variables["orderId"] != "ord_123" || store.saved.Variables["token"] != "tok_456" {
		t.Fatalf("expected saved env to contain dirty vars, got %+v", store.saved.Variables)
	}
	if !store.saved.IsSecret("API_KEY") {
		t.Fatal("expected existing secret metadata to be preserved")
	}
	if !store.saved.IsSecret("token") {
		t.Fatalf("expected sensitively named var 'token' to be marked secret, got secret keys %+v", store.saved.SecretKeys)
	}
	if store.saved.IsSecret("orderId") {
		t.Fatalf("expected non-sensitive var 'orderId' to remain plain, got secret keys %+v", store.saved.SecretKeys)
	}
	if persisted["orderId"] != "ord_123" || persisted["token"] != "tok_456" {
		t.Fatalf("expected returned persisted vars to match dirty vars, got %+v", persisted)
	}
}

func TestResolvePersistEnvironmentNameUsesExplicitOrActiveEnv(t *testing.T) {
	store := &persistTestStore{activeEnv: "active-beta"}

	if got, err := ResolvePersistEnvironmentName(store, "explicit-beta"); err != nil || got != "explicit-beta" {
		t.Fatalf("expected explicit env name, got %q err=%v", got, err)
	}
	if got, err := ResolvePersistEnvironmentName(store, ""); err != nil || got != "active-beta" {
		t.Fatalf("expected active env name, got %q err=%v", got, err)
	}

	store.activeEnv = ""
	if _, err := ResolvePersistEnvironmentName(store, ""); err == nil {
		t.Fatal("expected clear error when persist has no explicit or active environment")
	}
}

func TestEnvStorageSaveAndGet(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_storage.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env := &Environment{
		ID:        "env-test-1",
		Name:      "Test Environment",
		Variables: map[string]string{"BASE_URL": "https://test.com"},
		ParentID:  "",
	}

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to save environment: %v", err)
	}

	retrieved, err := envStore.GetEnv("env-test-1")
	if err != nil {
		t.Fatalf("failed to get environment: %v", err)
	}

	if retrieved.ID != env.ID {
		t.Errorf("expected ID '%s', got '%s'", env.ID, retrieved.ID)
	}
	if retrieved.Name != env.Name {
		t.Errorf("expected Name '%s', got '%s'", env.Name, retrieved.Name)
	}
	if retrieved.Variables["BASE_URL"] != "https://test.com" {
		t.Errorf("expected BASE_URL 'https://test.com', got '%s'", retrieved.Variables["BASE_URL"])
	}
}

func TestEnvStorageDelete(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_delete.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env := &Environment{
		ID:        "env-to-delete",
		Name:      "Delete Me",
		Variables: map[string]string{"KEY": "value"},
		ParentID:  "",
	}

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to save environment: %v", err)
	}

	if err := envStore.DeleteEnv("env-to-delete"); err != nil {
		t.Fatalf("failed to delete environment: %v", err)
	}

	_, err := envStore.GetEnv("env-to-delete")
	if err == nil {
		t.Error("expected error when getting deleted environment, got nil")
	}
}

func TestEnvStorageList(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_list.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env1 := &Environment{ID: "env-1", Name: "Environment 1", Variables: map[string]string{"A": "1"}, ParentID: ""}
	env2 := &Environment{ID: "env-2", Name: "Environment 2", Variables: map[string]string{"B": "2"}, ParentID: ""}
	env3 := &Environment{ID: "env-3", Name: "Environment 3", Variables: map[string]string{"C": "3"}, ParentID: ""}

	for _, env := range []*Environment{env1, env2, env3} {
		if err := envStore.SaveEnv(env); err != nil {
			t.Fatalf("failed to save environment %s: %v", env.ID, err)
		}
	}

	envs, err := envStore.ListEnvs()
	if err != nil {
		t.Fatalf("failed to list environments: %v", err)
	}

	if len(envs) != 3 {
		t.Errorf("expected 3 environments, got %d", len(envs))
	}
}

func TestEnvStorageUpdate(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_update.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env := &Environment{
		ID:        "env-update-test",
		Name:      "Original Name",
		Variables: map[string]string{"ORIGINAL": "value"},
		ParentID:  "",
	}

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to save environment: %v", err)
	}

	env.Name = "Updated Name"
	env.Variables["NEW_KEY"] = "new_value"

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to update environment: %v", err)
	}

	retrieved, err := envStore.GetEnv("env-update-test")
	if err != nil {
		t.Fatalf("failed to get updated environment: %v", err)
	}

	if retrieved.Name != "Updated Name" {
		t.Errorf("expected Name 'Updated Name', got '%s'", retrieved.Name)
	}
	if retrieved.Variables["ORIGINAL"] != "value" {
		t.Errorf("expected ORIGINAL variable to still exist")
	}
	if retrieved.Variables["NEW_KEY"] != "new_value" {
		t.Errorf("expected NEW_KEY variable to exist with value 'new_value'")
	}
}

func TestEnvStorageGetNonExistent(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_nonexistent.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	_, err := envStore.GetEnv("non-existent-env")
	if err == nil {
		t.Error("expected error when getting non-existent environment, got nil")
	}
}

func TestEnvStorageSaveWithoutID(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_env_no_id.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env := &Environment{
		Name:      "No ID Environment",
		Variables: map[string]string{"KEY": "value"},
		ParentID:  "",
	}

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to save environment without ID: %v", err)
	}

	if env.ID == "" {
		t.Error("expected ID to be auto-generated")
	}

	retrieved, err := envStore.GetEnv(env.ID)
	if err != nil {
		t.Fatalf("failed to get environment by auto-generated ID: %v", err)
	}

	if retrieved.Name != "No ID Environment" {
		t.Errorf("expected Name 'No ID Environment', got '%s'", retrieved.Name)
	}
}

func TestSecretEncryptionRoundTrip(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_secret_roundtrip.db")

	db := storage.NewLMDBWithPath(dbPath)
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)

	env := &Environment{
		ID:         "secret-test-env",
		Name:       "Secret Test",
		Variables:  map[string]string{"API_KEY": "super-secret-key-12345", "BASE_URL": "https://api.example.com"},
		SecretKeys: map[string]bool{"API_KEY": true},
		ParentID:   "",
	}

	if err := envStore.SaveEnv(env); err != nil {
		t.Fatalf("failed to save environment with secret: %v", err)
	}

	retrieved, err := envStore.GetEnv("secret-test-env")
	if err != nil {
		t.Fatalf("failed to get environment: %v", err)
	}

	if !retrieved.IsSecret("API_KEY") {
		t.Error("API_KEY should be marked as secret")
	}

	if retrieved.Variables["API_KEY"] != "super-secret-key-12345" {
		t.Errorf("API_KEY should be decrypted, got %q", retrieved.Variables["API_KEY"])
	}

	if retrieved.Variables["BASE_URL"] != "https://api.example.com" {
		t.Errorf("BASE_URL should NOT be decrypted, got %q", retrieved.Variables["BASE_URL"])
	}
}

func TestEnvStorageSaveDoesNotMutateOrDoubleEncrypt(t *testing.T) {
	db := storage.NewLMDBWithPath(filepath.Join(t.TempDir(), "test_no_double_enc.db"))
	if err := db.Open(); err != nil {
		t.Fatalf("failed to open DB: %v", err)
	}
	defer db.Close()

	envStore := NewEnvStorage(db)
	e := &Environment{
		ID:         "env-double",
		Name:       "Double",
		Variables:  map[string]string{"API_KEY": "sk-test-123"},
		SecretKeys: map[string]bool{"API_KEY": true},
	}

	if err := envStore.SaveEnv(e); err != nil {
		t.Fatalf("first SaveEnv failed: %v", err)
	}
	if e.Variables["API_KEY"] != "sk-test-123" {
		t.Fatalf("SaveEnv mutated caller secret value to %q", e.Variables["API_KEY"])
	}

	// Saving again (and saving a raw encrypted value) must not double-encrypt.
	if err := envStore.SaveEnv(e); err != nil {
		t.Fatalf("second SaveEnv failed: %v", err)
	}
	raw, err := db.DB.Get([]byte("env:env-double"), nil)
	if err != nil {
		t.Fatalf("raw get failed: %v", err)
	}
	if string(raw) == "" || len(raw) == 0 {
		t.Fatal("expected non-empty raw env")
	}
	got, err := envStore.GetEnv("env-double")
	if err != nil {
		t.Fatalf("GetEnv failed: %v", err)
	}
	if got.Variables["API_KEY"] != "sk-test-123" {
		t.Fatalf("expected decrypted secret %q, got %q", "sk-test-123", got.Variables["API_KEY"])
	}

	// Verify already-encrypted values passed directly to SaveEnv are not double-encrypted.
	key, err := GetOrCreateMachineKey()
	if err != nil {
		t.Fatalf("GetOrCreateMachineKey failed: %v", err)
	}
	alreadyEnc, err := secrets.Encrypt(key, "sk-test-456")
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	e2 := &Environment{
		ID:         "env-preenc",
		Name:       "PreEnc",
		Variables:  map[string]string{"API_KEY": alreadyEnc},
		SecretKeys: map[string]bool{"API_KEY": true},
	}
	if err := envStore.SaveEnv(e2); err != nil {
		t.Fatalf("SaveEnv pre-encrypted failed: %v", err)
	}
	got2, err := envStore.GetEnv("env-preenc")
	if err != nil {
		t.Fatalf("GetEnv pre-encrypted failed: %v", err)
	}
	if got2.Variables["API_KEY"] != "sk-test-456" {
		t.Fatalf("expected pre-encrypted secret %q, got %q", "sk-test-456", got2.Variables["API_KEY"])
	}
}

func TestSecretMasking(t *testing.T) {
	env := &Environment{
		ID:         "mask-test-env",
		Name:       "Mask Test",
		Variables:  map[string]string{"API_KEY": "secret-value", "BASE_URL": "https://api.example.com"},
		SecretKeys: map[string]bool{"API_KEY": true},
		ParentID:   "",
	}

	if !env.IsSecret("API_KEY") {
		t.Error("API_KEY should be marked as secret")
	}

	if env.IsSecret("BASE_URL") {
		t.Error("BASE_URL should NOT be marked as secret")
	}

	maskedSecret := secrets.Mask(env.Variables["API_KEY"])
	if maskedSecret != "*****" {
		t.Errorf("secret value should be masked as *****, got %q", maskedSecret)
	}
}
