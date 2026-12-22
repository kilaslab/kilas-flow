// Package jwtkey reads the key and algorithm a JWT Auth credential holds, for
// the endpoint that verifies a caller's token and the node that signs one.
package jwtkey

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math"
	"strings"
)

// families maps each algorithm this server signs and verifies onto the key
// material it needs. An algorithm not in this map, "none" included, is refused
// before a token is even looked at, which is what stops an algorithm-confusion
// token from being honoured because its header named something the credential's
// own algorithm never agreed to.
var families = map[string]string{
	"HS256": "hmac", "HS384": "hmac", "HS512": "hmac",
	"RS256": "rsa", "RS384": "rsa", "RS512": "rsa",
	"PS256": "rsa", "PS384": "rsa", "PS512": "rsa",
	"ES256": "ecdsa", "ES384": "ecdsa", "ES512": "ecdsa",
}

// keyTypes is the credential's declared key type each family reads: an HS token
// the shared passphrase, an RS, PS or ES token a PEM key.
var keyTypes = map[string]string{
	"hmac": "passphrase", "rsa": "pemKey", "ecdsa": "pemKey",
}

// What can be wrong with a credential. Each reads after "the credential".
var (
	ErrAlgorithm  = errors.New("names an algorithm this server cannot verify")
	ErrKeyType    = errors.New("names a key type that does not match its algorithm")
	ErrNoSecret   = errors.New("has no secret")
	ErrNoPublic   = errors.New("has no public key")
	ErrBadPublic  = errors.New("does not hold a usable public key")
	ErrNoPrivate  = errors.New("has no private key, which signing with this algorithm needs")
	ErrBadPrivate = errors.New("does not hold a usable private key for its algorithm")
)

// Verifying is the algorithm the credential names and the key its tokens are
// verified with. No other algorithm may be accepted for that key.
func Verifying(fields map[string]string) (algorithm string, key any, err error) {
	algorithm, family, err := agreed(fields)
	if err != nil {
		return "", nil, err
	}
	if family == "hmac" {
		key, err = secret(fields)
		return algorithm, key, err
	}
	if strings.TrimSpace(fields["publicKey"]) == "" {
		return "", nil, ErrNoPublic
	}
	key, ok := parsePublicKey(fields["publicKey"], family)
	if !ok {
		return "", nil, ErrBadPublic
	}
	return algorithm, key, nil
}

// Signing is the algorithm the credential names and the key a token is signed
// with.
func Signing(fields map[string]string) (algorithm string, key any, err error) {
	algorithm, family, err := agreed(fields)
	if err != nil {
		return "", nil, err
	}
	if family == "hmac" {
		key, err = secret(fields)
		return algorithm, key, err
	}
	if strings.TrimSpace(fields["privateKey"]) == "" {
		return "", nil, ErrNoPrivate
	}
	key, ok := parsePrivateKey(fields["privateKey"], family)
	if !ok {
		return "", nil, ErrBadPrivate
	}
	return algorithm, key, nil
}

// agreed checks that the credential's declared key type is the one its
// algorithm reads. Choosing the key material by algorithm alone would accept a
// PEM public key offered as an HMAC secret, the RSA-to-HMAC confusion, in which
// material this server returns as non-secret (`publicKey` is not a secret
// field) becomes a signing key that whoever can read the credential can use. An
// absent key type is a passphrase, which is the field's own default.
func agreed(fields map[string]string) (algorithm, family string, err error) {
	algorithm = strings.TrimSpace(fields["algorithm"])
	family, known := families[algorithm]
	if !known {
		return "", "", ErrAlgorithm
	}
	keyType := strings.TrimSpace(fields["keyType"])
	if keyType == "" {
		keyType = keyTypes["hmac"]
	}
	if keyType != keyTypes[family] {
		return "", "", ErrKeyType
	}
	return algorithm, family, nil
}

func secret(fields map[string]string) (any, error) {
	if fields["secret"] == "" {
		return nil, ErrNoSecret
	}
	return []byte(fields["secret"]), nil
}

// parsePublicKey reads the first PEM block of a credential's public key field
// as the key family the credential's algorithm named.
//
// PKIX is the spelling an exported public key usually takes; PKCS#1 is what an
// RSA key exported by older tooling looks like, so both are accepted for the
// rsa family. Anything else — a certificate, a private key, a different key
// type — is refused rather than coerced.
func parsePublicKey(encoded string, family string) (any, bool) {
	block, _ := pem.Decode([]byte(encoded))
	if block == nil {
		return nil, false
	}
	if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		switch family {
		case "rsa":
			if rsaKey, ok := parsed.(*rsa.PublicKey); ok {
				return rsaKey, true
			}
		case "ecdsa":
			if ecdsaKey, ok := parsed.(*ecdsa.PublicKey); ok {
				return ecdsaKey, true
			}
		}
		return nil, false
	}
	if family == "rsa" {
		if rsaKey, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
			return rsaKey, true
		}
	}
	return nil, false
}

// parsePrivateKey reads the first PEM block that holds a private key of the
// family: PKCS#8, PKCS#1 for RSA or SEC1 for an elliptic curve.
func parsePrivateKey(encoded string, family string) (any, bool) {
	for rest := []byte(encoded); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return nil, false
		}
		if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			switch key := parsed.(type) {
			case *rsa.PrivateKey:
				return key, family == "rsa"
			case *ecdsa.PrivateKey:
				return key, family == "ecdsa"
			}
			return nil, false
		}
		if family == "rsa" {
			if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
				return key, true
			}
		} else if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return key, true
		}
	}
}

// Claims reads what a token says into item data. A number is a float64, as
// everywhere in an item, unless that would change it. A whole number past 2^53,
// as many databases number their rows, is kept as its digits in text, because
// rounded it would be somebody else's.
func Claims(claims map[string]any) map[string]any {
	out := make(map[string]any, len(claims))
	for name, value := range claims {
		out[name] = claim(value)
	}
	return out
}

func claim(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return Claims(typed)
	case []any:
		out := make([]any, len(typed))
		for index, element := range typed {
			out[index] = claim(element)
		}
		return out
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return typed.String()
		}
		if whole, err := typed.Int64(); err == nil {
			if whole > 1<<53 || whole < -(1<<53) {
				return typed.String()
			}
		} else if number == math.Trunc(number) && !strings.ContainsAny(typed.String(), ".eE") {
			return typed.String()
		}
		return number
	default:
		return value
	}
}
