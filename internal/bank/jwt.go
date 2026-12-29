package bank

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	jwtIssuer   = "enablebanking.com"
	jwtAudience = "api.enablebanking.com"
	jwtTTL      = 10 * time.Minute
)

type jwtHeader struct {
	Type      string `json:"typ"`
	Algorithm string `json:"alg"`
	KeyID     string `json:"kid"`
}

type jwtClaims struct {
	Issuer    string `json:"iss"`
	Audience  string `json:"aud"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

func ParseRSAPrivateKey(input string) (*rsa.PrivateKey, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", "\n"), `\n`, "\n"))
	if normalized == "" {
		return nil, errors.New("empty private key")
	}

	block, _ := pem.Decode([]byte(normalized))
	if block == nil {
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(normalized, "\n", ""))
		if err == nil {
			block, _ = pem.Decode(decoded)
		}
	}
	if block == nil {
		return nil, errors.New("failed to decode PEM private key")
	}

	if pkcs1Key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return pkcs1Key, nil
	}

	pkcs8Key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	rsaKey, ok := pkcs8Key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not an RSA key")
	}
	return rsaKey, nil
}

func SignJWT(appID string, privateKey *rsa.PrivateKey, now time.Time, ttl time.Duration) (string, error) {
	if strings.TrimSpace(appID) == "" {
		return "", errors.New("empty Enable Banking app ID")
	}
	if privateKey == nil {
		return "", errors.New("nil RSA private key")
	}

	headerBytes, err := json.Marshal(jwtHeader{
		Type:      "JWT",
		Algorithm: "RS256",
		KeyID:     appID,
	})
	if err != nil {
		return "", fmt.Errorf("marshal jwt header: %w", err)
	}

	iat := now.UTC().Unix()
	claimsBytes, err := json.Marshal(jwtClaims{
		Issuer:    jwtIssuer,
		Audience:  jwtAudience,
		IssuedAt:  iat,
		ExpiresAt: iat + int64(ttl.Seconds()),
	})
	if err != nil {
		return "", fmt.Errorf("marshal jwt claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))

	sig, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
