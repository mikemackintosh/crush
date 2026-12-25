package config

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const (
	securityTool    = "/usr/bin/security"
	keychainService = "Crush-credentials"
	// keychainTimeout leaves room for someone to answer an unlock prompt.
	keychainTimeout = 30 * time.Second
	// errSecItemNotFound, as the security tool reports it.
	securityExitNotFound = 44
)

// keychain stores secrets in the login keychain through the security tool.
// Crush builds without cgo, which rules out calling the framework directly.
//
// Items made this way can be read back by anything that runs the same tool
// as this user. That keeps tokens out of file searches and backups; it is
// not a barrier against a program that sets out to get them.
type keychain struct{}

// defaultSecretStore never returns the real keychain to a test binary:
// tests save fake logins, and those would pile up in the developer's own.
func defaultSecretStore() secretStore {
	if testing.Testing() {
		return nil
	}
	return keychain{}
}

func (keychain) run(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), keychainTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == securityExitNotFound {
			return "", errSecretNotFound
		}
		// The tool's own output is left out on purpose: it can echo the
		// command, and the command holds the secret.
		return "", fmt.Errorf("security %s: %w", args[0], err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func (k keychain) Get(account string) (string, error) {
	return k.run("", "find-generic-password", "-s", keychainService, "-a", account, "-w")
}

// Set passes the secret on stdin, because arguments are visible to every
// process on the machine. In that mode the tool does not reliably report a
// failed command, so the item is read back.
func (k keychain) Set(account, secret string) error {
	line := fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", keychainService, account, secret)
	if _, err := k.run(line, "-i"); err != nil {
		return err
	}
	got, err := k.Get(account)
	if err != nil {
		return fmt.Errorf("keychain did not keep the item: %w", err)
	}
	if got != secret {
		return errors.New("keychain returned a different value than was stored")
	}
	return nil
}

func (k keychain) Delete(account string) error {
	_, err := k.run("", "delete-generic-password", "-s", keychainService, "-a", account)
	return err
}
