//go:build !darwin

package config

// defaultSecretStore is nil here: tokens stay in the config file, which is
// readable by its owner only.
func defaultSecretStore() secretStore { return nil }
