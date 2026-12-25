package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/oauth"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// fakeKeychain is an in-memory secretStore.
type fakeKeychain struct {
	mu     sync.Mutex
	items  map[string]string
	setErr error
	getErr error
	onGet  func()
}

func (f *fakeKeychain) Get(account string) (string, error) {
	if f.onGet != nil {
		f.onGet()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.items[account]
	if !ok {
		return "", errSecretNotFound
	}
	return v, nil
}

func (f *fakeKeychain) Set(account, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.items[account] = secret
	return nil
}

func (f *fakeKeychain) Delete(account string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.items, account)
	return nil
}

// useFakeKeychain swaps the package-level store, so its callers must not be
// parallel.
func useFakeKeychain(t *testing.T) *fakeKeychain {
	t.Helper()
	f := &fakeKeychain{items: map[string]string{}}
	old := tokenStore
	tokenStore = f
	t.Cleanup(func() { tokenStore = old })
	return f
}

// forgetTokens empties the cache, as a new process would start.
func forgetTokens() { tokenCache.Clear() }

func vaultStore(t *testing.T, content string) (*ConfigStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crush.json")
	if content != "" {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return &ConfigStore{config: &Config{Providers: csync.NewMap[string, ProviderConfig]()}, globalDataPath: path}, path
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

const plaintextConfig = `{"options":{"tui":{"compact_mode":true}},` +
	`"providers":{"my.gw":{"base_url":"https://gw","api_key":"SECRET-at","oauth":{"access_token":"SECRET-at","refresh_token":"SECRET-rt","expires_in":1,"expires_at":42,"client":{"client_id":"c","client_secret":"SECRET-cs"}}},` +
	`"openai":{"api_key":"typed-key","oauth":{"access_token":"SECRET-oa","expires_in":1,"expires_at":43}}},` +
	`"mcp":{"box":{"type":"http","url":"https://box","oauth":true,"oauth_token":{"access_token":"SECRET-mcp","refresh_token":"SECRET-mrt","expires_in":1,"expires_at":44}}}}`

// The point of all this: after an upgrade the file holds no token under any
// name, and a new process still sees every login.
func TestTokenVault_MigratesEveryTokenOutOfTheFile(t *testing.T) {
	useFakeKeychain(t)
	s, path := vaultStore(t, plaintextConfig)
	s.sealStoredTokens()

	onDisk := fileText(t, path)
	require.NotContains(t, onDisk, "SECRET")
	require.Contains(t, onDisk, "typed-key", "an API key that is not a login's mirror stays")
	require.True(t, gjson.Get(onDisk, "options.tui.compact_mode").Bool())

	forgetTokens()
	data, err := readConfigFile(path)
	require.NoError(t, err)
	require.JSONEq(t, plaintextConfig, string(data))
}

// Refresh tokens rotate: the old one must not linger in the keychain, and a
// peer must see the file change.
func TestTokenVault_RotationReplacesTheStoredToken(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, "")
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "a1", RefreshToken: "r1", ExpiresAt: 1})))
	first := fileText(t, path)
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "a2", RefreshToken: "r2", ExpiresAt: 1})))

	require.NotEqual(t, first, fileText(t, path))
	require.Len(t, f.items, 1)
	forgetTokens()
	tok, err := s.loadTokenFromDisk(ScopeGlobal, "gw")
	require.NoError(t, err)
	require.Equal(t, "r2", tok.RefreshToken)
}

func TestTokenVault_LogoutDeletesTheStoredToken(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, "")
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "a1", RefreshToken: "r1"})))
	require.NotEmpty(t, f.items)
	require.NoError(t, s.RemoveConfigField(ScopeGlobal, "providers.gw.api_key"))
	require.NoError(t, s.RemoveConfigField(ScopeGlobal, "providers.gw.oauth"))
	require.Empty(t, f.items)
	require.NotContains(t, fileText(t, path), "keychain")
}

// Ordinary settings are written far more often than tokens, and must not
// disturb a login.
func TestTokenVault_UnrelatedWriteKeepsTheReference(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, plaintextConfig)
	s.sealStoredTokens()
	ref := gjson.Get(fileText(t, path), "mcp.box.oauth_token").Raw
	n := len(f.items)
	require.NoError(t, s.SetConfigField(ScopeGlobal, "options.debug", true))
	require.Equal(t, ref, gjson.Get(fileText(t, path), "mcp.box.oauth_token").Raw)
	require.Len(t, f.items, n)
}

// Writing plaintext when the keychain refuses would undo the protection
// without anyone knowing.
func TestTokenVault_StoreFailureNeverWritesPlaintext(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, `{"options":{}}`)
	f.setErr = errors.New("locked")
	err := s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "SECRET"}))
	require.ErrorContains(t, err, "locked")
	require.NotContains(t, err.Error(), "SECRET")
	require.JSONEq(t, `{"options":{}}`, fileText(t, path))
}

// Failing to migrate leaves the user signed in, with the file as it was.
func TestTokenVault_FailedMigrationKeepsTheLogin(t *testing.T) {
	f := useFakeKeychain(t)
	f.setErr = errors.New("locked")
	s, path := vaultStore(t, plaintextConfig)
	s.sealStoredTokens()
	require.JSONEq(t, plaintextConfig, fileText(t, path))
}

// A locked keychain reads as signed out, not as a token made of nothing, and
// must not cost the login: the reference survives writes until it unlocks.
func TestTokenVault_UnreadableKeychainIsTemporary(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, `{"mcp":{"box":{"oauth_token":{"access_token":"a","refresh_token":"r"}}}}`)
	s.sealStoredTokens()
	forgetTokens()

	f.getErr = errors.New("locked")
	data, err := readConfigFile(path)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(data, "mcp.box").Exists(), "a token-only entry must not become an empty server")
	require.NoError(t, s.SetConfigField(ScopeGlobal, "options.debug", true))

	f.getErr = nil
	data, err = readConfigFile(path)
	require.NoError(t, err)
	require.Equal(t, "r", gjson.GetBytes(data, "mcp.box.oauth_token.refresh_token").String())
}

// A peer can rotate the token between our reading the file and asking for
// the secret. That must yield the peer's token, not a sign-out.
func TestTokenVault_ReadSurvivesAPeersRotation(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, "")
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "a1", RefreshToken: "r1"})))
	forgetTokens()
	var once sync.Once
	f.onGet = func() {
		once.Do(func() {
			require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", &oauth.Token{AccessToken: "a2", RefreshToken: "r2"})))
			forgetTokens()
		})
	}
	data, err := readConfigFile(path)
	require.NoError(t, err)
	require.Equal(t, "r2", gjson.GetBytes(data, "providers.gw.oauth.refresh_token").String())
}

// A config copied to another path refers to the original's tokens; editing
// the copy must not sign the original out.
func TestTokenVault_CopiedFileCannotDeleteTheOriginalsToken(t *testing.T) {
	f := useFakeKeychain(t)
	s, path := vaultStore(t, plaintextConfig)
	s.sealStoredTokens()
	n := len(f.items)
	other, _ := vaultStore(t, fileText(t, path))
	require.NoError(t, other.RemoveConfigField(ScopeGlobal, "mcp.box.oauth_token"))
	require.Len(t, f.items, n)
}

// The refresh path reads and writes through the vault too.
func TestTokenVault_RefreshRoundTrip(t *testing.T) {
	useFakeKeychain(t)
	s, path := vaultStore(t, "")
	old := &oauth.Token{AccessToken: "SECRET-1", RefreshToken: "SECRET-r1"}
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("gw", old)))
	s.config.Providers.Set("gw", ProviderConfig{ID: "gw", OAuthToken: old})
	s.exchangeToken = func(_ context.Context, _, rt string) (*oauth.Token, error) {
		require.Equal(t, "SECRET-r1", rt)
		return &oauth.Token{AccessToken: "SECRET-2", RefreshToken: "SECRET-r2", ExpiresIn: 3600, ExpiresAt: 1 << 40}, nil
	}
	require.NoError(t, s.RefreshOAuthToken(t.Context(), ScopeGlobal, "gw"))
	require.NotContains(t, fileText(t, path), "SECRET")
	forgetTokens()
	tok, err := s.loadTokenFromDisk(ScopeGlobal, "gw")
	require.NoError(t, err)
	require.Equal(t, "SECRET-r2", tok.RefreshToken)
}

// A ChatGPT login exceeds what the macOS tool takes in one command.
func TestTokenVault_LargeTokenIsSplit(t *testing.T) {
	f := useFakeKeychain(t)
	s, _ := vaultStore(t, "")
	big := strings.Repeat("x", 9000)
	require.NoError(t, s.SetConfigFields(ScopeGlobal, tokenFields("openai", &oauth.Token{AccessToken: big})))
	require.Greater(t, len(f.items), 1)
	for _, v := range f.items {
		require.LessOrEqual(t, len(v), secretPartSize)
	}
	forgetTokens()
	tok, err := s.loadTokenFromDisk(ScopeGlobal, "openai")
	require.NoError(t, err)
	require.Equal(t, big, tok.AccessToken)
	require.NoError(t, s.RemoveConfigField(ScopeGlobal, "providers.openai.oauth"))
	require.Empty(t, f.items)
}
