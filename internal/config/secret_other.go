//go:build !windows

package config

import (
	"encoding/base64"
	"strings"
)

func ProtectSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return "plain:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func UnprotectSecret(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, "plain:"))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
