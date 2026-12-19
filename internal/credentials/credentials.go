package credentials

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"gopkg.in/yaml.v2"

	"github.com/smartcontractkit/cre-cli/internal/creconfig"
	"github.com/smartcontractkit/cre-cli/internal/redact"
)

type CreLoginTokenSet struct {
	AccessToken  string `json:"access_token"  yaml:"AccessToken"` // #nosec G117 -- matches OAuth token response field
	IDToken      string `json:"id_token"      yaml:"IDToken"`
	RefreshToken string `json:"refresh_token" yaml:"RefreshToken"` // #nosec G117 -- matches OAuth token response field
	ExpiresIn    int    `json:"expires_in"    yaml:"ExpiresIn"`
	TokenType    string `json:"token_type"    yaml:"TokenType"`
	// LoggedInAt is when `cre login` completed. Token refreshes keep it, so it shows how old the session is.
	LoggedInAt time.Time `json:"-" yaml:"LoggedInAt,omitempty"`
}

type Credentials struct {
	Tokens      *CreLoginTokenSet `yaml:"tokens"`
	APIKey      string            `yaml:"api_key"` // #nosec G117 -- credential stored in secure config file
	AuthType    string            `yaml:"auth_type"`
	IsValidated bool              `yaml:"-"`
	OrgID       string            `yaml:"-"`
	log         *zerolog.Logger
}

const (
	CreApiKeyVar   = "CRE_API_KEY"
	AuthTypeApiKey = "api-key"
	AuthTypeBearer = "bearer"
	ConfigFile     = "cre.yaml"

	// DeploymentAccessStatusFullAccess indicates the organization has full deployment access
	DeploymentAccessStatusFullAccess = "FULL_ACCESS"
)

// DeploymentAccess holds information about an organization's deployment access status
type DeploymentAccess struct {
	HasAccess bool   // Whether the organization has deployment access
	Status    string // The raw status value (e.g., "FULL_ACCESS", "PENDING", etc.)
}

// UngatedOrgRequiredMsg is the error message shown when an organization does not have ungated access.
var UngatedOrgRequiredMsg = "\n✖ Workflow deployment is currently in early access. We're onboarding organizations gradually.\n\nWant to deploy?\n→ Run 'cre account access' to request access\n"

func New(logger *zerolog.Logger) (*Credentials, error) {
	cfg := &Credentials{
		AuthType: AuthTypeBearer,
		log:      logger,
	}
	if key := os.Getenv(CreApiKeyVar); key != "" {
		cfg.APIKey = key
		cfg.AuthType = AuthTypeApiKey
		return cfg, nil
	}

	path, err := creconfig.FilePath(ConfigFile)
	if err != nil {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("you are not logged in, run cre login and try again")
	}

	if err := yaml.Unmarshal(data, &cfg.Tokens); err != nil {
		return nil, err
	}
	if cfg.Tokens == nil || cfg.Tokens.AccessToken == "" {
		return nil, fmt.Errorf("you are not logged in, run cre login and try again")
	}
	return cfg, nil
}

func SaveCredentials(tokenSet *CreLoginTokenSet) error {
	dir, err := creconfig.EnsureDir()
	if err != nil {
		return err
	}

	path := filepath.Join(dir, ConfigFile)
	data, err := yaml.Marshal(tokenSet) //nolint:gosec // G117 -- intentionally persisting tokens to secure config file
	if err != nil {
		return fmt.Errorf("marshal token set: %w", err)
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename temp file %s to %s: %w", tmp, path, err)
	}
	return nil
}

// SecureRemove overwrites a file with zeroes before deleting it.
func SecureRemove(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}

	size := info.Size()
	if size > 0 {
		zeros := make([]byte, size)
		if _, err := f.WriteAt(zeros, 0); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return err
		}
	}

	if err := f.Close(); err != nil {
		return err
	}
	return os.Remove(path)
}

// decodeJWTClaims extracts the claims map from the access token JWT payload.
func (c *Credentials) decodeJWTClaims() (map[string]interface{}, error) {
	if c.Tokens == nil || c.Tokens.AccessToken == "" {
		return nil, fmt.Errorf("no access token available")
	}

	parts := strings.Split(c.Tokens.AccessToken, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid JWT token format")
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("failed to decode JWT payload: %w", err)
	}

	var claims map[string]interface{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("failed to unmarshal JWT claims: %w", err)
	}

	if safeClaims := redact.SafeJWTClaimsForLog(claims); safeClaims != nil {
		c.log.Debug().Interface("claims", safeClaims).Msg("JWT claims decoded")
	}
	return claims, nil
}

// GetOrgID returns the organization ID from the access token.
func (c *Credentials) GetOrgID() (string, error) {
	if c.AuthType == AuthTypeApiKey {
		return "", fmt.Errorf("org_id is not available for API key authentication")
	}

	claims, err := c.decodeJWTClaims()
	if err != nil {
		return "", err
	}

	orgID, ok := claims["org_id"].(string)
	if !ok || orgID == "" {
		return "", fmt.Errorf("org_id claim not found in access token")
	}

	return orgID, nil
}

// GetEmail returns the authenticated user's email address from the access token.
// It is not available for API key authentication.
func (c *Credentials) GetEmail() (string, error) {
	if c.AuthType == AuthTypeApiKey {
		return "", fmt.Errorf("email is not available for API key authentication")
	}

	claims, err := c.decodeJWTClaims()
	if err != nil {
		return "", err
	}

	// The email claim is namespaced (e.g. "https://api.cre.chain.link/email"),
	// so find it by looking for any key ending with "email".
	for key, value := range claims {
		if strings.HasSuffix(key, "email") {
			if email, ok := value.(string); ok && email != "" {
				return email, nil
			}
		}
	}

	return "", fmt.Errorf("email claim not found in access token")
}

// GetDeploymentAccessStatus returns the deployment access status for the organization.
// This can be used to check and display whether the user has deployment access.
func (c *Credentials) GetDeploymentAccessStatus() (*DeploymentAccess, error) {
	// API keys can only be generated on ungated organizations, so they always have access
	if c.AuthType == AuthTypeApiKey {
		return &DeploymentAccess{
			HasAccess: true,
			Status:    DeploymentAccessStatusFullAccess,
		}, nil
	}

	// For JWT bearer tokens, we need to parse the token and check the organization_status claim
	claims, err := c.decodeJWTClaims()
	if err != nil {
		return nil, err
	}

	// Dynamically find the organization_status claim by looking for any key ending with "organization_status"
	var orgStatus string
	var orgStatusKey string
	for key, value := range claims {
		if strings.HasSuffix(key, "organization_status") {
			if status, ok := value.(string); ok {
				orgStatus = status
				orgStatusKey = key
				break
			}
		}
	}

	c.log.Debug().Str("claim_key", orgStatusKey).Str("organization_status", orgStatus).Msg("checking organization status claim")

	hasAccess := orgStatus == DeploymentAccessStatusFullAccess
	c.log.Debug().Str("organization_status", orgStatus).Bool("has_access", hasAccess).Msg("deployment access status retrieved")

	return &DeploymentAccess{
		HasAccess: hasAccess,
		Status:    orgStatus,
	}, nil
}

// CheckIsUngatedOrganization verifies that the organization associated with the credentials
// has FULL_ACCESS status (is not gated). This check is required for certain operations like
// workflow key linking.
func (c *Credentials) CheckIsUngatedOrganization() error {
	access, err := c.GetDeploymentAccessStatus()
	if err != nil {
		return err
	}

	if !access.HasAccess {
		return errors.New(UngatedOrgRequiredMsg)
	}

	return nil
}
