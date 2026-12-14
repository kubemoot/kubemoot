/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package gateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// DefaultTokenFile is the ServiceAccount token every pod of the cluster mounts by default.
const DefaultTokenFile = "/var/run/secrets/kubernetes.io/serviceaccount/token"

// IssuerOf reads the issuer claim of a ServiceAccount token. It does not check the signature: the
// token is the operator's own, read from its own pod, and only its issuer is wanted, the issuer the
// cluster signs every ServiceAccount token with.
func IssuerOf(token string) (string, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return "", errors.New("the token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("the token payload is not base64: %w", err)
	}
	var claims struct {
		Issuer string `json:"iss"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", fmt.Errorf("the token payload is not JSON: %w", err)
	}
	if claims.Issuer == "" {
		return "", errors.New("the token names no issuer")
	}
	return claims.Issuer, nil
}

// IssuerFromFile reads the issuer from a token file.
func IssuerFromFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return IssuerOf(string(raw))
}
