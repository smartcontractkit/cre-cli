package credentials

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/smartcontractkit/cre-cli/internal/creconfig"
	"github.com/smartcontractkit/cre-cli/internal/testutil"
	"github.com/smartcontractkit/cre-cli/internal/testutil/testjwt"
)

func TestNew_Default(t *testing.T) {
	t.Setenv(CreApiKeyVar, "")
	t.Setenv("HOME", t.TempDir())
	logger := testutil.NewTestLogger()

	_, err := New(logger)
	if err == nil || err.Error() != "you are not logged in, run cre login and try again" {
		t.Fatalf("expected error %q, got %v", "you are not logged in, run cre login and try again", err)
	}
}

func TestNew_WithEnvAPIKey(t *testing.T) {
	t.Setenv(CreApiKeyVar, "env-key")
	t.Setenv("HOME", t.TempDir())
	logger := testutil.NewTestLogger()

	cfg, err := New(logger)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.APIKey != "env-key" {
		t.Errorf("expected APIKey %q, got %q", "env-key", cfg.APIKey)
	}
	if cfg.AuthType != AuthTypeApiKey {
		t.Errorf("expected AuthType %q, got %q", AuthTypeApiKey, cfg.AuthType)
	}
}
func TestNew_WithConfigFile(t *testing.T) {
	t.Setenv(CreApiKeyVar, "")
	tDir := t.TempDir()
	t.Setenv("HOME", tDir)

	dir, err := creconfig.EnsureDir()
	if err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}
	file := filepath.Join(dir, ConfigFile)
	content := `AccessToken: "file-token"
IDToken: "id-token"
RefreshToken: "refresh-token"
ExpiresIn:  99
TokenType:  "file-type"
`
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}
	logger := testutil.NewTestLogger()

	cfg, err := New(logger)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got := cfg.Tokens.AccessToken; got != "file-token" {
		t.Errorf("expected AccessToken %q, got %q", "file-token", got)
	}
	if got := cfg.Tokens.IDToken; got != "id-token" {
		t.Errorf("expected IDToken %q, got %q", "id-token", got)
	}
	if got := cfg.Tokens.RefreshToken; got != "refresh-token" {
		t.Errorf("expected RefreshToken %q, got %q", "refresh-token", got)
	}
	if got := cfg.Tokens.ExpiresIn; got != 99 {
		t.Errorf("expected ExpiresIn %d, got %d", 99, got)
	}
	if got := cfg.Tokens.TokenType; got != "file-type" {
		t.Errorf("expected TokenType %q, got %q", "file-type", got)
	}
	if cfg.APIKey != "" {
		t.Errorf("expected empty APIKey, got %q", cfg.APIKey)
	}
	if cfg.AuthType != AuthTypeBearer {
		t.Errorf("expected AuthType %q, got %q", AuthTypeBearer, cfg.AuthType)
	}
}

func createTestJWT(claims map[string]interface{}) string {
	return testjwt.CreateTestJWTWithClaims(claims)
}

func TestGetOrgID_BearerWithOrgID(t *testing.T) {
	logger := testutil.NewTestLogger()
	token := createTestJWT(map[string]interface{}{
		"sub":    "user123",
		"org_id": "org_abc123",
	})

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{AccessToken: token},
		log:      logger,
	}

	orgID, err := creds.GetOrgID()
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if orgID != "org_abc123" {
		t.Errorf("expected org_id %q, got %q", "org_abc123", orgID)
	}
}

func TestGetOrgID_MissingClaim(t *testing.T) {
	logger := testutil.NewTestLogger()
	token := createTestJWT(map[string]interface{}{
		"sub": "user123",
	})

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{AccessToken: token},
		log:      logger,
	}

	_, err := creds.GetOrgID()
	if err == nil {
		t.Fatal("expected error for missing org_id claim, got nil")
	}
	if !strings.Contains(err.Error(), "org_id claim not found") {
		t.Errorf("expected org_id not found error, got: %v", err)
	}
}

func TestGetOrgID_EmptyClaim(t *testing.T) {
	logger := testutil.NewTestLogger()
	token := createTestJWT(map[string]interface{}{
		"sub":    "user123",
		"org_id": "",
	})

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{AccessToken: token},
		log:      logger,
	}

	_, err := creds.GetOrgID()
	if err == nil {
		t.Fatal("expected error for empty org_id, got nil")
	}
}

func TestGetOrgID_APIKeyReturnsError(t *testing.T) {
	logger := testutil.NewTestLogger()
	creds := &Credentials{
		AuthType: AuthTypeApiKey,
		APIKey:   "test-key",
		log:      logger,
	}

	_, err := creds.GetOrgID()
	if err == nil {
		t.Fatal("expected error for API key auth, got nil")
	}
	if !strings.Contains(err.Error(), "not available for API key") {
		t.Errorf("expected API key error, got: %v", err)
	}
}

func TestGetOrgID_InvalidJWT(t *testing.T) {
	logger := testutil.NewTestLogger()
	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{AccessToken: "not-a-jwt"},
		log:      logger,
	}

	_, err := creds.GetOrgID()
	if err == nil {
		t.Fatal("expected error for invalid JWT, got nil")
	}
}

func TestGetOrgID_NoToken(t *testing.T) {
	logger := testutil.NewTestLogger()
	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{},
		log:      logger,
	}

	_, err := creds.GetOrgID()
	if err == nil {
		t.Fatal("expected error for empty token, got nil")
	}
}

func TestCheckIsUngatedOrganization_APIKey(t *testing.T) {
	logger := testutil.NewTestLogger()
	creds := &Credentials{
		AuthType: AuthTypeApiKey,
		APIKey:   "test-api-key",
		log:      logger,
	}

	err := creds.CheckIsUngatedOrganization()
	if err != nil {
		t.Errorf("expected no error for API key auth, got: %v", err)
	}
}

func TestCheckIsUngatedOrganization_JWTWithFullAccess(t *testing.T) {
	testCases := []struct {
		name      string
		namespace string
	}{
		{
			name:      "production namespace",
			namespace: "https://api.cre.chain.link/",
		},
		{
			name:      "staging namespace",
			namespace: "https://graphql.cre.stage.internal.cldev.sh/",
		},
		{
			name:      "dev namespace",
			namespace: "https://graphql.cre.dev.internal.cldev.sh/",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := testutil.NewTestLogger()

			claims := map[string]interface{}{
				"sub":                                "user123",
				"org_id":                             "org456",
				tc.namespace + "organization_status": "FULL_ACCESS",
				tc.namespace + "email":               "test@example.com",
				tc.namespace + "organization_roles":  "ROOT",
			}

			token := createTestJWT(claims)

			creds := &Credentials{
				AuthType: AuthTypeBearer,
				Tokens: &CreLoginTokenSet{
					AccessToken: token,
				},
				log: logger,
			}

			err := creds.CheckIsUngatedOrganization()
			if err != nil {
				t.Errorf("expected no error for FULL_ACCESS organization, got: %v", err)
			}
		})
	}
}

func TestCheckIsUngatedOrganization_JWTWithMissingClaim(t *testing.T) {
	logger := testutil.NewTestLogger()

	claims := map[string]interface{}{
		"sub":                              "user123",
		"org_id":                           "org456",
		"https://api.cre.chain.link/email": "test@example.com",
		"https://api.cre.chain.link/organization_roles": "ROOT",
		// organization_status claim is missing
	}

	token := createTestJWT(claims)

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens: &CreLoginTokenSet{
			AccessToken: token,
		},
		log: logger,
	}

	err := creds.CheckIsUngatedOrganization()
	if err == nil {
		t.Error("expected error for missing organization_status claim, got nil")
	}
	if !strings.Contains(err.Error(), "early access") {
		t.Errorf("expected early access error, got: %v", err)
	}
}

func TestCheckIsUngatedOrganization_JWTWithEmptyStatus(t *testing.T) {
	logger := testutil.NewTestLogger()

	claims := map[string]interface{}{
		"sub":    "user123",
		"org_id": "org456",
		"https://api.cre.chain.link/organization_status": "",
	}

	token := createTestJWT(claims)

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens: &CreLoginTokenSet{
			AccessToken: token,
		},
		log: logger,
	}

	err := creds.CheckIsUngatedOrganization()
	if err == nil {
		t.Error("expected error for empty organization_status, got nil")
	}
	if !strings.Contains(err.Error(), "early access") {
		t.Errorf("expected early access error, got: %v", err)
	}
}

func TestCheckIsUngatedOrganization_JWTWithGatedStatus(t *testing.T) {
	logger := testutil.NewTestLogger()

	claims := map[string]interface{}{
		"sub":    "user123",
		"org_id": "org456",
		"https://api.cre.chain.link/organization_status": "GATED",
	}

	token := createTestJWT(claims)

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens: &CreLoginTokenSet{
			AccessToken: token,
		},
		log: logger,
	}

	err := creds.CheckIsUngatedOrganization()
	if err == nil {
		t.Error("expected error for GATED organization, got nil")
	}
	if !strings.Contains(err.Error(), "early access") {
		t.Errorf("expected early access error, got: %v", err)
	}
}

func TestCheckIsUngatedOrganization_JWTWithRestrictedStatus(t *testing.T) {
	logger := testutil.NewTestLogger()

	claims := map[string]interface{}{
		"sub":    "user123",
		"org_id": "org456",
		"https://api.cre.chain.link/organization_status": "RESTRICTED",
	}

	token := createTestJWT(claims)

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens: &CreLoginTokenSet{
			AccessToken: token,
		},
		log: logger,
	}

	err := creds.CheckIsUngatedOrganization()
	if err == nil {
		t.Error("expected error for RESTRICTED organization, got nil")
	}
	if !strings.Contains(err.Error(), "early access") {
		t.Errorf("expected early access error, got: %v", err)
	}
}

func TestCheckIsUngatedOrganization_InvalidJWTFormat(t *testing.T) {
	testCases := []struct {
		name  string
		token string
	}{
		{
			name:  "not enough parts",
			token: "header.payload",
		},
		{
			name:  "invalid base64",
			token: "invalid!@#.invalid!@#.invalid!@#",
		},
		{
			name:  "empty token",
			token: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := testutil.NewTestLogger()

			creds := &Credentials{
				AuthType: AuthTypeBearer,
				Tokens: &CreLoginTokenSet{
					AccessToken: tc.token,
				},
				log: logger,
			}

			err := creds.CheckIsUngatedOrganization()
			if err == nil {
				t.Error("expected error for invalid JWT format, got nil")
			}
		})
	}
}

func TestSecureRemove(t *testing.T) {
	t.Run("missing file is no-op", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.yaml")
		if err := SecureRemove(path); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
	})

	t.Run("overwrites with zeroes before delete", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ConfigFile)
		secret := []byte("AccessToken: super-secret-token\n")
		if err := os.WriteFile(path, secret, 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}

		if err := SecureRemove(path); err != nil {
			t.Fatalf("SecureRemove: %v", err)
		}

		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("expected file to be removed")
		}
	})
}

func TestDecodeJWTClaims_SafeDebugLogging(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	token := createTestJWT(map[string]interface{}{
		"sub":                              "user123",
		"org_id":                           "org456",
		"https://api.cre.chain.link/email": "test@example.com",
		"https://api.cre.chain.link/organization_status": "FULL_ACCESS",
	})

	creds := &Credentials{
		AuthType: AuthTypeBearer,
		Tokens:   &CreLoginTokenSet{AccessToken: token},
		log:      &logger,
	}

	if _, err := creds.decodeJWTClaims(); err != nil {
		t.Fatalf("decodeJWTClaims: %v", err)
	}

	logOutput := buf.String()
	if strings.Contains(logOutput, "test@example.com") {
		t.Fatalf("debug log leaked email claim: %s", logOutput)
	}
	if !strings.Contains(logOutput, "org456") {
		t.Fatalf("expected safe org_id in debug log, got: %s", logOutput)
	}
	if strings.Contains(logOutput, token) {
		t.Fatalf("debug log leaked raw JWT token: %s", logOutput)
	}
}

func TestSaveCredentials_KeepsLoggedInAt(t *testing.T) {
	t.Setenv(CreApiKeyVar, "")
	t.Setenv("HOME", t.TempDir())

	loggedInAt := time.Date(2026, 11, 20, 14, 3, 0, 0, time.UTC)
	if err := SaveCredentials(&CreLoginTokenSet{AccessToken: "token", LoggedInAt: loggedInAt}); err != nil {
		t.Fatalf("failed to save credentials: %v", err)
	}

	cfg, err := New(testutil.NewTestLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got := cfg.Tokens.LoggedInAt; !got.Equal(loggedInAt) {
		t.Errorf("expected LoggedInAt %v, got %v", loggedInAt, got)
	}
}

func TestSaveCredentials_OmitsUnknownLoggedInAt(t *testing.T) {
	t.Setenv(CreApiKeyVar, "")
	t.Setenv("HOME", t.TempDir())

	if err := SaveCredentials(&CreLoginTokenSet{AccessToken: "token"}); err != nil {
		t.Fatalf("failed to save credentials: %v", err)
	}

	path, err := creconfig.FilePath(ConfigFile)
	if err != nil {
		t.Fatalf("failed to get config path: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}
	if strings.Contains(string(data), "LoggedInAt") {
		t.Errorf("expected no LoggedInAt for an unknown sign-in time, got:\n%s", data)
	}

	cfg, err := New(testutil.NewTestLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.Tokens.LoggedInAt.IsZero() {
		t.Errorf("expected zero LoggedInAt, got %v", cfg.Tokens.LoggedInAt)
	}
}
