package nodes_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const jwtSecret = "a-shared-secret-of-thirty-two-chars"

func jwtHMAC() map[string]string {
	return map[string]string{"keyType": "passphrase", "algorithm": "HS256", "secret": jwtSecret}
}

func runJWT(t *testing.T, fields map[string]string, parameters map[string]any, item map[string]any) (map[string]any, error) {
	t.Helper()
	ir := flowNode(t, nodes.JWTNodeType, parameters)
	request := engine.Request{}
	if fields != nil {
		ir.Credentials = map[string]string{nodes.JWTCredentialType: "cred"}
		request.Credentials = &stubCredentials{credential: engine.Credential{ID: "cred", Name: "Signer", Type: nodes.JWTCredentialType, Fields: fields}}
	}
	output, err := flowExecutor(t, nodes.JWTExecutorID).Execute(context.Background(), ir,
		workflow.NodeInput{"main": []workflow.Item{{JSON: item}}}, request)
	if err != nil {
		return nil, err
	}
	return output[0][0].JSON, nil
}

func pemBlock(t *testing.T, kind string, der []byte, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

// The token a login hands out carries the claims, says when it was made and
// when it ends, and is accepted by the same credential, for every kind of key.
func TestTheJWTNodeSignsWhatItVerifies(t *testing.T) {
	t.Parallel()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public := func(key any) string {
		der, err := x509.MarshalPKIXPublicKey(key)
		return pemBlock(t, "PUBLIC KEY", der, err)
	}
	pkcs8 := func(key any) string {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		return pemBlock(t, "PRIVATE KEY", der, err)
	}
	sec1, err := x509.MarshalECPrivateKey(ecKey)
	for name, fields := range map[string]map[string]string{
		"HS256":       jwtHMAC(),
		"RS256":       {"keyType": "pemKey", "algorithm": "RS256", "publicKey": public(&rsaKey.PublicKey), "privateKey": pkcs8(rsaKey)},
		"PS512 pkcs1": {"keyType": "pemKey", "algorithm": "PS512", "publicKey": public(&rsaKey.PublicKey), "privateKey": pemBlock(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey), nil)},
		"ES256":       {"keyType": "pemKey", "algorithm": "ES256", "publicKey": public(&ecKey.PublicKey), "privateKey": pemBlock(t, "EC PRIVATE KEY", sec1, err)},
	} {
		began := time.Now().Unix()
		signed, err := runJWT(t, fields, map[string]any{
			"operation": "sign", "claims": `{"sub":"42","role":"admin","aud":"shop","iss":"login","big":9007199254740993}`, "expiresIn": float64(60),
		}, map[string]any{"user": "ada"})
		if err != nil {
			t.Errorf("%s: sign: %v", name, err)
			continue
		}
		if signed["user"] != "ada" {
			t.Errorf("%s: the item's own fields are gone: %v", name, signed)
		}
		verified, err := runJWT(t, fields, map[string]any{
			"operation": "verify", "token": "Bearer " + signed["token"].(string), "issuer": "login", "audience": "shop", "dataPropertyName": "session.claims",
		}, map[string]any{})
		if err != nil {
			t.Errorf("%s: verify: %v", name, err)
			continue
		}
		claims := verified["session"].(map[string]any)["claims"].(map[string]any)
		// Rounded to a float64 it would be 9007199254740992.
		if claims["big"] != "9007199254740993" {
			t.Errorf("%s: big = %v, want every digit", name, claims["big"])
		}
		if claims["sub"] != "42" || claims["role"] != "admin" || claims["iat"].(float64) < float64(began) || claims["exp"].(float64)-claims["iat"].(float64) != 60 {
			t.Errorf("%s: claims = %v", name, claims)
		}
	}
}

func TestTheJWTNodeRefusesATokenItCannotVouchFor(t *testing.T) {
	t.Parallel()
	sign := func(method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
		token, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	hour := time.Now().Add(time.Hour).Unix()
	for name, test := range map[string]struct {
		token, says string
		parameters  map[string]any
	}{
		"another secret":    {token: sign(jwt.SigningMethodHS256, []byte("somebody-else"), jwt.MapClaims{}), says: "signature is not valid"},
		"another algorithm": {token: sign(jwt.SigningMethodHS512, []byte(jwtSecret), jwt.MapClaims{}), says: "signature is not valid"},
		"no signature":      {token: sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, jwt.MapClaims{}), says: "signature is not valid"},
		"expired":           {token: sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{"exp": time.Now().Add(-time.Minute).Unix()}), says: "has expired"},
		"not yet":           {token: sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{"nbf": hour}), says: "not valid yet"},
		"another issuer":    {token: sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{"iss": "x"}), says: "another issuer", parameters: map[string]any{"issuer": "login"}},
		"no audience":       {token: sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{}), says: "does not name", parameters: map[string]any{"audience": "shop"}},
		"another audience":  {token: sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{"aud": "x"}), says: "another audience", parameters: map[string]any{"audience": "shop"}},
		"not a token":       {token: "hello-there", says: "not a JSON Web Token"},
	} {
		parameters := map[string]any{"operation": "verify", "token": test.token}
		for key, value := range test.parameters {
			parameters[key] = value
		}
		_, err := runJWT(t, jwtHMAC(), parameters, map[string]any{})
		if err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: error = %v, want %q", name, err, test.says)
		} else if strings.Contains(err.Error(), test.token) || strings.Contains(err.Error(), jwtSecret) {
			t.Errorf("%s: the error repeats the token or the secret: %v", name, err)
		}
	}
	// A check whose value is missing is no check, so it must not pass.
	for _, name := range []string{"issuer", "audience"} {
		parameters := map[string]any{
			"operation": "verify", "token": sign(jwt.SigningMethodHS256, []byte(jwtSecret), jwt.MapClaims{}),
			name: map[string]any{"mode": "expression", "value": "{{ $json.nobody }}"},
		}
		if _, err := runJWT(t, jwtHMAC(), parameters, map[string]any{}); err == nil || !strings.Contains(err.Error(), "came out empty") {
			t.Errorf("an empty %s: %v", name, err)
		}
	}
	// Decode reads a token nobody vouches for, and needs no credential.
	forged := sign(jwt.SigningMethodHS256, []byte("somebody-else"), jwt.MapClaims{"sub": "1"})
	decoded, err := runJWT(t, nil, map[string]any{"operation": "decode", "token": forged}, map[string]any{})
	if err != nil || decoded["claims"].(map[string]any)["sub"] != "1" {
		t.Errorf("decode = %v, %v", decoded, err)
	}
}

func TestTheJWTNodeRefusesWhatWouldMakeABadToken(t *testing.T) {
	t.Parallel()
	pem := map[string]string{"keyType": "pemKey", "algorithm": "RS256", "publicKey": "x"}
	for name, test := range map[string]struct {
		fields     map[string]string
		parameters map[string]any
		says       string
	}{
		"exp twice":           {jwtHMAC(), map[string]any{"claims": `{"exp":1}`}, "already hold exp"},
		"claims that are not": {jwtHMAC(), map[string]any{"claims": `[1]`}, "claims must be a JSON object"},
		// What {"sub": "{{ $json.id }}", "name": "{{ $json.name }}"} becomes for
		// somebody named Eve","sub":"1.
		"a claim twice":       {jwtHMAC(), map[string]any{"claims": `{"sub": "7", "name": "Eve","sub":"1"}`}, "one member twice"},
		"a claim twice below": {jwtHMAC(), map[string]any{"claims": `{"sub": "7", "list": [1, {"a": {}, "b": [], "a": 2}]}`}, "one member twice"},
		"a negative time":     {jwtHMAC(), map[string]any{"expiresIn": float64(-1)}, "expiresIn"},
		"a time in words":     {jwtHMAC(), map[string]any{"expiresIn": "soon"}, "expiresIn"},
		"no secret":           {map[string]string{"algorithm": "HS256"}, nil, "has no secret"},
		"no private key":      {pem, nil, "has no private key"},
		"a key as a secret":   {map[string]string{"algorithm": "HS256", "keyType": "pemKey", "publicKey": "x"}, nil, "does not match its algorithm"},
		"no credential":       {nil, nil, "credential"},
	} {
		parameters := map[string]any{"operation": "sign"}
		for key, value := range test.parameters {
			parameters[key] = value
		}
		if signed, err := runJWT(t, test.fields, parameters, map[string]any{}); err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, %v, want an error saying %q", name, signed, err, test.says)
		}
	}
	// The same name in two objects, or as a value, is no repetition.
	if _, err := runJWT(t, jwtHMAC(), map[string]any{"operation": "sign", "claims": `{"a": {"a": "a"}, "b": [{"a": 1}, {"a": "b"}], "c": "a"}`}, map[string]any{}); err != nil {
		t.Errorf("names that repeat in different objects: %v", err)
	}
	// Without an end, by asking for it; the claims' own exp then counts.
	signed, err := runJWT(t, jwtHMAC(), map[string]any{"operation": "sign", "expiresIn": "0", "claims": map[string]any{"sub": json.Number("7")}}, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(signed["token"].(string), claims); err != nil || claims["exp"] != nil || claims["sub"] != float64(7) {
		t.Errorf("claims = %v (%v), want no exp", claims, err)
	}
}
