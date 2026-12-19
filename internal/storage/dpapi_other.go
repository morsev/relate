//go:build !windows

package storage

func encryptSecret(plain string) (string, error) { return plain, nil }
func decryptSecret(enc string) (string, error)   { return enc, nil }
