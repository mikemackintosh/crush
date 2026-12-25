package config

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Uses the real login keychain with a throwaway item, so it is opt-in: a CI
// or ssh session has no unlocked keychain to use.
func TestKeychain_RoundTrip(t *testing.T) {
	if os.Getenv("CRUSH_TEST_KEYCHAIN") == "" {
		t.Skip("set CRUSH_TEST_KEYCHAIN=1 to use the real login keychain")
	}
	k := keychain{}
	account := newAccount(t.TempDir(), "test:round trip")
	t.Cleanup(func() { _ = k.Delete(account) })

	_, err := k.Get(account)
	require.ErrorIs(t, err, errSecretNotFound)

	secret := strings.Repeat("Ab1+/=", secretPartSize/6)
	require.NoError(t, k.Set(account, secret))
	got, err := k.Get(account)
	require.NoError(t, err)
	require.Equal(t, secret, got)

	require.NoError(t, k.Delete(account))
	_, err = k.Get(account)
	require.ErrorIs(t, err, errSecretNotFound)
}
