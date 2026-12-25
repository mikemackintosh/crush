package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"charm.land/catwalk/pkg/catwalk"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// OAuth tokens used to sit in the same JSON file as ordinary settings, on
// one line. Any search of that file for a model name printed live refresh
// tokens with it, which is how a coding agent leaked them into a transcript.
//
// Where the platform has a secret store, the file now holds a reference and
// the token lives in the store. The swap happens only where config bytes
// cross the disk boundary (seal on write, unseal on read), so nothing else
// in Crush knows about it. Elsewhere the token stays in the file, mode 0600.
//
// Every stored token gets a new account name and is never overwritten. The
// order is store the new one, replace the file, delete the old one, so the
// file never names a token that is not there. The changing reference is
// also what lets a running peer notice a rotated token.

// secretStore keeps small secrets outside the config file.
type secretStore interface {
	Get(account string) (string, error)
	Set(account, secret string) error
	Delete(account string) error
}

var errSecretNotFound = errors.New("secret not found")

// tokenStore is where OAuth tokens are kept, or nil to leave them in the
// config file. Tests replace it; see defaultSecretStore.
var tokenStore = defaultSecretStore()

// secretPartSize bounds one stored item. The macOS security tool reads
// commands in lines of at most 4096 bytes, and a ChatGPT login is larger
// than that on its own.
const secretPartSize = 2048

// tokenCache avoids asking the store again on every config reload. Entries
// cannot go stale, because an account is never rewritten.
var tokenCache sync.Map

// tokenRef is what the config file holds in place of a token.
type tokenRef struct {
	Account string `json:"keychain"`
	Parts   int    `json:"parts"`
	// ExpiresAt is repeated here so a person reading the file can tell
	// whether a login is current. Nothing reads it back.
	ExpiresAt int64 `json:"expires_at,omitempty"`
}

func (r tokenRef) part(i int) string { return fmt.Sprintf("%s:%d", r.Account, i) }

// tokenSlot is one place in the config file that can hold a token.
type tokenSlot struct {
	path   string // JSON path of the token.
	parent string // JSON path of the provider or server it belongs to.
	value  gjson.Result
	// keyPath is the JSON path of the api_key that mirrors the access
	// token, or empty where there is no mirror.
	keyPath string
	label   string
}

// ref returns the slot's reference, if it holds one.
func (t tokenSlot) ref() (tokenRef, bool) {
	var r tokenRef
	if !t.value.Get("keychain").Exists() {
		return r, false
	}
	err := json.Unmarshal([]byte(t.value.Raw), &r)
	return r, err == nil && r.Account != "" && r.Parts > 0
}

// plaintext reports whether the slot holds an actual token.
func (t tokenSlot) plaintext() bool {
	return !t.value.Get("keychain").Exists() &&
		(t.value.Get("access_token").String() != "" || t.value.Get("refresh_token").String() != "")
}

func tokenSlots(data []byte) []tokenSlot {
	var slots []tokenSlot
	collect := func(section, field string) {
		gjson.GetBytes(data, section).ForEach(func(id, entry gjson.Result) bool {
			v := entry.Get(field)
			if !v.IsObject() {
				return true
			}
			base := section + "." + gjson.Escape(id.String())
			slot := tokenSlot{path: base + "." + field, parent: base, value: v, label: section + ":" + id.String()}
			// OpenAI keeps its API key separate from the ChatGPT login; see
			// tokenFields.
			if section == "providers" && id.String() != string(catwalk.InferenceProviderOpenAI) {
				slot.keyPath = base + ".api_key"
			}
			slots = append(slots, slot)
			return true
		})
	}
	collect("providers", "oauth")
	collect("mcp", "oauth_token")
	return slots
}

// hasPlaintextTokens reports whether data holds a token that belongs in the
// secret store.
func hasPlaintextTokens(data []byte) bool {
	return slices.ContainsFunc(tokenSlots(data), tokenSlot.plaintext)
}

// accountPrefix ties stored tokens to one config file, so that a file copied
// from elsewhere can never cause another file's tokens to be deleted.
func accountPrefix(path string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return hex.EncodeToString(sum[:6]) + ":"
}

func newAccount(path, label string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(":._-", r):
			return r
		}
		return '_'
	}, label)
	var id [8]byte
	_, _ = rand.Read(id[:])
	return accountPrefix(path) + safe + ":" + hex.EncodeToString(id[:])
}

// sealTokens moves every plaintext token in data into the store and returns
// data with references in their place, plus the references it created. On
// error nothing is left behind in the store, and the caller must not write:
// falling back to plaintext would undo the protection without telling
// anyone.
func sealTokens(path string, data []byte) ([]byte, []tokenRef, error) {
	if tokenStore == nil {
		return data, nil, nil
	}
	var created []tokenRef
	fail := func(err error) ([]byte, []tokenRef, error) {
		deleteTokens(created)
		return nil, nil, err
	}
	for _, slot := range tokenSlots(data) {
		if !slot.plaintext() {
			continue
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(slot.value.Raw))
		ref := tokenRef{Account: newAccount(path, slot.label), ExpiresAt: slot.value.Get("expires_at").Int()}
		for chunk := range slices.Chunk([]byte(encoded), secretPartSize) {
			ref.Parts++
			if err := tokenStore.Set(ref.part(ref.Parts), string(chunk)); err != nil {
				created = append(created, ref)
				return fail(fmt.Errorf("store token for %s: %w", slot.label, err))
			}
		}
		created = append(created, ref)
		tokenCache.Store(ref.Account, slot.value.Raw)

		var err error
		if data, err = sjson.SetBytes(data, slot.path, ref); err != nil {
			return fail(err)
		}
		// The mirrored key is the same secret under another name.
		if slot.keyPath != "" && gjson.GetBytes(data, slot.keyPath).String() == slot.value.Get("access_token").String() {
			if data, err = sjson.DeleteBytes(data, slot.keyPath); err != nil {
				return fail(err)
			}
		}
	}
	return data, created, nil
}

// unsealTokens puts the stored tokens back in place of their references. A
// token that cannot be read is dropped from the result, which reads as
// signed out, and ok is false. The file keeps its reference, so a keychain
// that was only locked works again on the next load.
func unsealTokens(data []byte) (out []byte, ok bool) {
	if !bytes.Contains(data, []byte(`"keychain"`)) || !json.Valid(data) {
		return data, true
	}
	out, ok = data, true
	for _, slot := range tokenSlots(data) {
		ref, isRef := slot.ref()
		if !isRef {
			continue
		}
		raw, err := loadToken(ref)
		if err != nil {
			slog.Warn("Failed to read OAuth token from the keychain", "for", slot.label, "error", err)
			ok = false
			if next, dErr := sjson.DeleteBytes(out, slot.path); dErr == nil {
				out = next
			}
			// An entry that held only a token must go with it, or an empty server
			// or provider would appear in its place.
			if gjson.GetBytes(out, slot.parent).Raw == "{}" {
				if next, dErr := sjson.DeleteBytes(out, slot.parent); dErr == nil {
					out = next
				}
			}
			continue
		}
		if next, sErr := sjson.SetRawBytes(out, slot.path, []byte(raw)); sErr == nil {
			out = next
		}
		if slot.keyPath != "" && !gjson.GetBytes(out, slot.keyPath).Exists() {
			if next, sErr := sjson.SetBytes(out, slot.keyPath, gjson.Get(raw, "access_token").String()); sErr == nil {
				out = next
			}
		}
	}
	return out, ok
}

func loadToken(ref tokenRef) (string, error) {
	if v, ok := tokenCache.Load(ref.Account); ok {
		return v.(string), nil
	}
	if tokenStore == nil {
		return "", errors.New("no secret store on this platform")
	}
	var encoded strings.Builder
	for i := 1; i <= ref.Parts; i++ {
		part, err := tokenStore.Get(ref.part(i))
		if err != nil {
			return "", err
		}
		encoded.WriteString(part)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded.String())
	if err != nil || !json.Valid(raw) {
		return "", errors.New("stored token is damaged")
	}
	tokenCache.Store(ref.Account, string(raw))
	return string(raw), nil
}

// deleteTokens removes stored tokens, best effort: a leftover is an unused
// keychain item, not a reason to fail a config write that already landed.
func deleteTokens(refs []tokenRef) {
	if tokenStore == nil {
		return
	}
	for _, ref := range refs {
		tokenCache.Delete(ref.Account)
		for i := 1; i <= ref.Parts; i++ {
			if err := tokenStore.Delete(ref.part(i)); err != nil && !errors.Is(err, errSecretNotFound) {
				slog.Warn("Failed to delete old OAuth token from the keychain", "error", err)
			}
		}
	}
}

// droppedTokens lists the tokens before refers to and after does not,
// limited to those belonging to the config file at path.
func droppedTokens(path string, before, after []byte) []tokenRef {
	refs := func(data []byte) map[string]tokenRef {
		m := map[string]tokenRef{}
		for _, slot := range tokenSlots(data) {
			if r, ok := slot.ref(); ok && strings.HasPrefix(r.Account, accountPrefix(path)) {
				m[r.Account] = r
			}
		}
		return m
	}
	old := refs(before)
	for account := range refs(after) {
		delete(old, account)
	}
	return slices.Collect(maps.Values(old))
}

// writeSealed replaces the config file at path, moving tokens to the secret
// store on the way. before is the file's current content. The caller holds
// the config lock.
func writeSealed(path string, before, after []byte) error {
	sealed, created, err := sealTokens(path, after)
	if err != nil {
		return err
	}
	if err := atomicWriteFile(path, sealed, 0o600); err != nil {
		deleteTokens(created)
		return err
	}
	deleteTokens(droppedTokens(path, before, sealed))
	return nil
}

// readConfigFile reads a JSON config file with its tokens in place.
//
// Another Crush may rotate a token between our reading the file and asking
// the store for it, which deletes the one we were about to read. The file
// already names the new one by then, so read it again.
func readConfigFile(path string) ([]byte, error) {
	var last []byte
	for {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out, ok := unsealTokens(data)
		if ok || bytes.Equal(data, last) {
			return out, nil
		}
		last = data
	}
}

// sealStoredTokens moves tokens an earlier version left in the config files
// into the secret store. On failure they stay where they are and keep
// working.
func (s *ConfigStore) sealStoredTokens() {
	if tokenStore == nil {
		return
	}
	for _, scope := range []Scope{ScopeGlobal, ScopeWorkspace} {
		path, err := s.configPath(scope)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || !hasPlaintextTokens(data) {
			continue
		}
		if err := s.atomicWrite(scope, func(current []byte) ([]byte, error) { return current, nil }); err != nil {
			slog.Warn("Failed to move OAuth tokens to the keychain; they remain in the config file", "path", path, "error", err)
			continue
		}
		slog.Info("Moved OAuth tokens from the config file to the keychain", "path", path)
	}
}
