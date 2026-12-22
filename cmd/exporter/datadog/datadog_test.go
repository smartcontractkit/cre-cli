package datadog_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/cmd/exporter/datadog"
	"github.com/smartcontractkit/cre-cli/internal/client/exportdestinationclient"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

const canaryKey = "0123456789abcdef0123456789abcdef"

type fakeAPI struct {
	existing    *exportdestinationclient.Destination
	getErr      error
	setEnabErr  error
	upserts     []exportdestinationclient.UpsertInput
	upsertedKey string
	enabledArgs []bool
}

func (f *fakeAPI) Get(context.Context) (*exportdestinationclient.Destination, error) {
	return f.existing, f.getErr
}

func (f *fakeAPI) Upsert(_ context.Context, in exportdestinationclient.UpsertInput) (*exportdestinationclient.Destination, error) {
	f.upserts = append(f.upserts, in)
	if in.APIKey != nil {
		f.upsertedKey = in.APIKey.Reveal()
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	enabled := in.Enabled != nil && *in.Enabled
	if in.Enabled == nil && f.existing != nil {
		enabled = f.existing.Enabled
	}
	return &exportdestinationclient.Destination{Site: in.Site, Enabled: enabled, APIKeyUpdatedAt: &now, CreatedAt: &now, UpdatedAt: &now}, nil
}

func (f *fakeAPI) SetEnabled(_ context.Context, enabled bool) (*exportdestinationclient.Destination, error) {
	f.enabledArgs = append(f.enabledArgs, enabled)
	if f.setEnabErr != nil {
		return nil, f.setEnabErr
	}
	return &exportdestinationclient.Destination{Site: "us1", Enabled: enabled}, nil
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	old := os.Stdout
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf strings.Builder
	_, _ = io.Copy(&buf, r)
	return buf.String()
}

func bearerCtx() *runtime.Context {
	return &runtime.Context{Credentials: &credentials.Credentials{AuthType: credentials.AuthTypeBearer}}
}

func handler(t *testing.T, api *fakeAPI, stdin string, env map[string]string, tty bool) *datadog.Handler {
	t.Helper()
	h := datadog.NewHandlerWithClient(bearerCtx(), api, strings.NewReader(stdin))
	datadog.SetTestHooks(h, datadog.TestHooks{
		StdinIsTTY: tty,
		LookupEnv: func(k string) (string, bool) {
			v, ok := env[k]
			return v, ok
		},
		PromptSecret: func(string, func(string) error) (string, error) { return canaryKey, nil },
		SelectSite:   func() (string, error) { return "eu1", nil },
		Confirm:      func(string) (bool, error) { return true, nil },
	})
	return h
}

func TestRequiresLogin(t *testing.T) {
	t.Parallel()

	h := datadog.NewHandlerWithClient(&runtime.Context{}, &fakeAPI{}, strings.NewReader(""))
	err := h.ExecuteGet(context.Background(), datadog.GetInputs{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cre login")
}

func TestRejectsAPIKeyAuth(t *testing.T) {
	t.Parallel()

	ctx := &runtime.Context{Credentials: &credentials.Credentials{AuthType: credentials.AuthTypeApiKey, APIKey: "x"}}
	h := datadog.NewHandlerWithClient(ctx, &fakeAPI{}, strings.NewReader(""))
	for name, fn := range map[string]func() error{
		"get":    func() error { return h.ExecuteGet(context.Background(), datadog.GetInputs{}) },
		"set":    func() error { return h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1"}) },
		"toggle": func() error { return h.ExecuteToggle(context.Background(), datadog.ToggleInputs{Enabled: true}) },
	} {
		err := fn()
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "with an API key", name)
	}
}

func TestGet_NoneConfigured_JSON(t *testing.T) {
	h := handler(t, &fakeAPI{}, "", nil, false)
	out := captureStdout(t, func() {
		require.NoError(t, h.ExecuteGet(context.Background(), datadog.GetInputs{OutputFormat: "json"}))
	})
	assert.Equal(t, "null", strings.TrimSpace(out))
}

func TestGet_JSON(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1", Enabled: true, APIKeyUpdatedAt: &now}}
	h := handler(t, api, "", nil, false)

	out := captureStdout(t, func() {
		require.NoError(t, h.ExecuteGet(context.Background(), datadog.GetInputs{OutputFormat: "json"}))
	})
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	assert.Equal(t, "us1", got["site"])
	assert.Equal(t, true, got["enabled"])
	assert.NotContains(t, got, "apiKey")
}

func TestGet_PlatformErrorsAreFriendly(t *testing.T) {
	api := &fakeAPI{getErr: exportdestinationclient.ErrForbidden}
	err := handler(t, api, "", nil, false).ExecuteGet(context.Background(), datadog.GetInputs{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "organization admin")
}

func TestSet_Create_KeyFromEnv(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)

	out := captureStdout(t, func() {
		err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "US1", NonInteractive: true, Enable: true, EnableSet: true, OutputFormat: "json"})
		require.NoError(t, err)
	})
	require.Len(t, api.upserts, 1)
	assert.Equal(t, "us1", api.upserts[0].Site)
	assert.Equal(t, canaryKey, api.upsertedKey)
	require.NotNil(t, api.upserts[0].Enabled)
	assert.True(t, *api.upserts[0].Enabled)
	assert.NotContains(t, out, canaryKey)
}

func TestSet_Create_KeyFromStdin(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, canaryKey+"\n", nil, false)

	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", NonInteractive: true, APIKeyStdin: true}))
	})
	assert.Equal(t, canaryKey, api.upsertedKey)
	assert.Nil(t, api.upserts[0].Enabled, "export stays off unless asked")
}

func TestSet_Create_KeyFromHiddenPrompt_AndEnablePrompt(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", nil, true)

	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1"}))
	})
	assert.Equal(t, canaryKey, api.upsertedKey)
	require.NotNil(t, api.upserts[0].Enabled)
	assert.True(t, *api.upserts[0].Enabled, "interactive create asks whether to enable")
}

func TestSet_Create_SitePromptedWhenInteractive(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, true)

	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{}))
	})
	assert.Equal(t, "eu1", api.upserts[0].Site)
}

func TestSet_Create_NonInteractiveNeedsSite(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{NonInteractive: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--site")
	assert.Empty(t, api.upserts)
}

func TestSet_NoKeyAvailable(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", nil, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", NonInteractive: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no Datadog API key")
	assert.Contains(t, err.Error(), "--non-interactive is set", "the error says why the prompt is off")
	assert.Empty(t, api.upserts)
}

func TestSet_NoKey_NotATerminal_SaysWhy(t *testing.T) {
	h := handler(t, &fakeAPI{}, "", nil, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stdin is not a terminal")
}

func TestSet_InvalidKey_NeverEchoed(t *testing.T) {
	bad := "not-a-valid-key-but-secret-looking-value"
	api := &fakeAPI{}
	h := handler(t, api, bad, nil, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", NonInteractive: true, APIKeyStdin: true})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), bad)
	assert.Contains(t, err.Error(), "32 hexadecimal")
	assert.Empty(t, api.upserts)
}

func TestSet_InvalidSite(t *testing.T) {
	h := handler(t, &fakeAPI{}, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)
	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "datadoghq.evil.test", NonInteractive: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--site")
}

func TestSet_Existing_SiteCannotChange(t *testing.T) {
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1"}}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "eu1", NonInteractive: true, Yes: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't be changed")
	assert.Empty(t, api.upserts)
}

func TestSet_Existing_RotationNeedsYesWhenNonInteractive(t *testing.T) {
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1"}}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{NonInteractive: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--yes")
	assert.Empty(t, api.upserts)
}

func TestSet_Existing_RotatesWithYes_ReusesSite(t *testing.T) {
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1", Enabled: true}}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)

	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{NonInteractive: true, Yes: true}))
	})
	require.Len(t, api.upserts, 1)
	assert.Equal(t, "us1", api.upserts[0].Site)
	assert.Nil(t, api.upserts[0].Enabled, "rotation leaves export as it was")
}

func TestSet_Existing_DeclinedConfirmationChangesNothing(t *testing.T) {
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1"}}
	h := handler(t, api, "", map[string]string{datadog.APIKeyEnvVar: canaryKey}, true)
	datadog.SetTestHooks(h, datadog.TestHooks{
		StdinIsTTY: true,
		LookupEnv:  func(string) (string, bool) { return canaryKey, true },
		Confirm:    func(string) (bool, error) { return false, nil },
	})

	var err error
	captureStdout(t, func() {
		err = h.ExecuteSet(context.Background(), datadog.SetInputs{})
	})
	require.ErrorIs(t, err, datadog.ErrCancelled)
	assert.Empty(t, api.upserts)
}

func TestSet_Existing_NoPromptForKeyBeforeConfirmationCheck(t *testing.T) {
	api := &fakeAPI{existing: &exportdestinationclient.Destination{Site: "us1"}}
	h := handler(t, api, "", nil, true)
	datadog.SetTestHooks(h, datadog.TestHooks{
		StdinIsTTY: true,
		LookupEnv:  func(string) (string, bool) { return "", false },
		PromptSecret: func(string, func(string) error) (string, error) {
			t.Fatal("must not ask for the key before the site check")
			return "", nil
		},
	})

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "eu1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't be changed")
}

type blockingReader struct{ unblock chan struct{} }

func (b blockingReader) Read([]byte) (int, error) { <-b.unblock; return 0, io.EOF }

func TestSet_StdinThatNeverArrivesTimesOut(t *testing.T) {
	api := &fakeAPI{}
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	h := datadog.NewHandlerWithClient(bearerCtx(), api, blockingReader{unblock})
	datadog.SetTestHooks(h, datadog.TestHooks{
		StdinTimeout: 50 * time.Millisecond,
		LookupEnv:    func(string) (string, bool) { return "", false },
	})

	err := h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", NonInteractive: true, APIKeyStdin: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
	assert.Empty(t, api.upserts)
}

func TestToggle(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, "", nil, false)

	captureStdout(t, func() {
		require.NoError(t, h.ExecuteToggle(context.Background(), datadog.ToggleInputs{Enabled: true}))
		require.NoError(t, h.ExecuteToggle(context.Background(), datadog.ToggleInputs{Enabled: false}))
	})
	assert.Equal(t, []bool{true, false}, api.enabledArgs)
}

func TestToggle_NotConfigured(t *testing.T) {
	api := &fakeAPI{setEnabErr: errors.Join(exportdestinationclient.ErrNotFound)}
	err := handler(t, api, "", nil, false).ExecuteToggle(context.Background(), datadog.ToggleInputs{Enabled: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cre exporter datadog set")
}

func TestSet_JSONOutputIsValidWithPipedKey(t *testing.T) {
	h := handler(t, &fakeAPI{}, canaryKey+"\n", nil, false)
	out := captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", Yes: true, NonInteractive: true, APIKeyStdin: true, OutputFormat: "json"}))
	})
	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &v), "stdout was: %q", out)
	assert.Equal(t, "us1", v["site"])
}

func TestSet_APIKeyStdinBeatsEnv(t *testing.T) {
	newKey := strings.Repeat("b", 32)
	api := &fakeAPI{}
	h := handler(t, api, newKey+"\n", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)
	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", Yes: true, NonInteractive: true, APIKeyStdin: true}))
	})
	assert.Equal(t, newKey, api.upsertedKey)
}

func TestSet_PipedStdinIsIgnoredWithoutFlag(t *testing.T) {
	api := &fakeAPI{}
	h := handler(t, api, strings.Repeat("b", 32)+"\n", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false)
	captureStdout(t, func() {
		require.NoError(t, h.ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", Yes: true, NonInteractive: true}))
	})
	assert.Equal(t, canaryKey, api.upsertedKey)
}

func TestSet_APIKeyStdinErrors(t *testing.T) {
	t.Run("stdin is a terminal", func(t *testing.T) {
		api := &fakeAPI{}
		err := handler(t, api, "", nil, true).ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", APIKeyStdin: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "piped to stdin")
		assert.Empty(t, api.upserts)
	})
	t.Run("stdin is empty", func(t *testing.T) {
		api := &fakeAPI{}
		err := handler(t, api, "  \n", map[string]string{datadog.APIKeyEnvVar: canaryKey}, false).ExecuteSet(context.Background(), datadog.SetInputs{Site: "us1", NonInteractive: true, APIKeyStdin: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stdin was empty")
		assert.Empty(t, api.upserts, "must not fall back to the env key")
	})
}
