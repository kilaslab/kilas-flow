package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jwtkey"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	JWTNodeType       = "kilasflow.jwt"
	JWTExecutorID     = "core.jwt"
	JWTCredentialType = "jwtAuth"

	JWTOperationSign   = "sign"
	JWTOperationVerify = "verify"
	JWTOperationDecode = "decode"
)

// jwtNode signs and reads JSON Web Tokens with the credential an API Endpoint
// verifies its callers with, so a login workflow hands out the tokens the
// other endpoints accept and the secret stays in the credential.
func jwtNode() node.Definition {
	when := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	return node.Definition{
		Type:        JWTNodeType,
		Version:     workflow.V(1),
		DisplayName: "JWT",
		Description: "Signs a JSON Web Token, or verifies or decodes one, with the credential your endpoints check their callers with.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:id-card"},
		IconColor:   "#6366f1",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{
			Type: JWTCredentialType, Required: true, VisibleWhen: when(JWTOperationSign, JWTOperationVerify),
		}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: JWTOperationSign,
				Options: []node.PropertyOption{
					{Label: "Sign", Value: JWTOperationSign},
					{Label: "Verify", Value: JWTOperationVerify},
					{Label: "Decode", Value: JWTOperationDecode},
				},
				Description: "Verify fails the item when the signature is wrong or the token has expired. Decode only reads what a token says and proves nothing about who wrote it.",
			},
			{
				Key: "claims", Label: "Claims", Kind: node.PropertyJSON, Default: "{}",
				Description: "What the token says, as a JSON object. Write anything a user typed as {{ { sub: String($json.id), name: $json.name } }}, not between quotes inside the JSON, where it could add claims of its own. Anyone who holds the token can read it. The time of signing is added as iat.",
				VisibleWhen: when(JWTOperationSign),
			},
			{
				Key: "expiresIn", Label: "Expires in (seconds)", Kind: node.PropertyNumber, Default: 3600,
				Description: "How long the token is accepted, written as exp. 0 makes one that never expires. A token cannot be taken back, so keep it short. Every endpoint that uses this credential accepts it: sign a token that is for something else, such as a password reset, with another credential.",
				VisibleWhen: when(JWTOperationSign),
			},
			{
				Key: "token", Label: "Token", Kind: node.PropertyString,
				Description: "The token to read. A leading \"Bearer \" is ignored.",
				VisibleWhen: when(JWTOperationVerify, JWTOperationDecode),
			},
			{
				Key: "issuer", Label: "Issuer", Kind: node.PropertyString,
				Description: "Accept only a token whose iss claim is this. Left out, any is accepted.",
				VisibleWhen: when(JWTOperationVerify),
			},
			{
				Key: "audience", Label: "Audience", Kind: node.PropertyString,
				Description: "Accept only a token whose aud claim names this. Left out, any is accepted.",
				VisibleWhen: when(JWTOperationVerify),
			},
			{
				Key: "dataPropertyName", Label: "Property name", Kind: node.PropertyString,
				Description: "The field the result is written to: token when signing and claims when reading, unless you name another. Dot notation reaches a nested field.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     JWTExecutorID,
		Validate:       validateJWT,
	}
}

func validateJWT(n workflow.Node) error {
	if expression.IsExpression(n.Parameters["operation"]) {
		return nil
	}
	switch operation := cryptoText(n.Parameters["operation"], JWTOperationSign); operation {
	case JWTOperationSign:
	case JWTOperationVerify, JWTOperationDecode:
		if statementText(n.Parameters, "token") == "" {
			return fmt.Errorf("token is required for the %s operation", operation)
		}
	default:
		return fmt.Errorf("operation must be sign, verify or decode")
	}
	return nil
}

func executeJWT(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var fields map[string]string
	credentialFields := func() (map[string]string, error) {
		if fields != nil {
			return fields, nil
		}
		if request.Credentials == nil {
			return nil, errors.New("credentials are not available in this runtime")
		}
		credential, found, err := request.ResolveAttachedCredential(ctx, ir, JWTCredentialType)
		if err != nil {
			return nil, err
		}
		if !found || credential.Type != JWTCredentialType {
			return nil, errors.New("a JWT Auth credential is required")
		}
		fields = credential.Fields
		return fields, nil
	}
	out := make([]workflow.Item, 0, len(input["main"]))
	for index, item := range input["main"] {
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		name, result := "claims", any(nil)
		switch operation := cryptoText(parameters["operation"], JWTOperationSign); operation {
		case JWTOperationSign:
			name = "token"
			result, err = signJWT(parameters, credentialFields)
		case JWTOperationVerify:
			result, err = verifyJWT(ir.Parameters, parameters, credentialFields)
		case JWTOperationDecode:
			claims := jwt.MapClaims{}
			if _, _, parseErr := jwt.NewParser(jwt.WithJSONNumber()).ParseUnverified(presentedJWT(parameters), claims); parseErr != nil {
				err = errors.New("this is not a JSON Web Token")
			}
			result = jwtkey.Claims(claims)
		default:
			err = fmt.Errorf("operation %q is not supported: use sign, verify or decode", operation)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		built := cloneItem(item)
		if built.JSON == nil {
			built.JSON = map[string]any{}
		}
		if err := setPath(built.JSON, cryptoText(parameters["dataPropertyName"], name), result); err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		out = append(out, built)
	}
	return workflow.NodeOutput{out}, nil
}

func signJWT(parameters map[string]any, credential func() (map[string]string, error)) (any, error) {
	if text, isText := parameters["claims"].(string); isText && repeatsAKey(text) {
		return nil, errors.New("the claims name one member twice: build them as an object, {{ { sub: $json.id } }}, so a value cannot add claims of its own")
	}
	given, err := jsonObjectParameter(parameters["claims"], "claims")
	if err != nil {
		return nil, err
	}
	// Text too: an expression that is not the whole value answers with it.
	seconds, err := strconv.ParseFloat(cryptoText(parameters["expiresIn"], "3600"), 64)
	if err != nil || seconds < 0 || seconds != math.Trunc(seconds) || seconds > maxJWTSeconds {
		return nil, fmt.Errorf("expiresIn must be a whole number of seconds from 0 to %d", int64(maxJWTSeconds))
	}
	fields, err := credential()
	if err != nil {
		return nil, err
	}
	algorithm, key, err := jwtkey.Signing(fields)
	if err != nil {
		return nil, fmt.Errorf("the JWT credential %w", err)
	}
	now := time.Now()
	claims := make(jwt.MapClaims, len(given)+2)
	for claim, value := range given {
		claims[claim] = value
	}
	claims["iat"] = now.Unix()
	if seconds > 0 {
		if _, twice := claims["exp"]; twice {
			return nil, errors.New("the claims already hold exp: set Expires In to 0 to keep it")
		}
		claims["exp"] = now.Unix() + int64(seconds)
	}
	token, err := jwt.NewWithClaims(jwt.GetSigningMethod(algorithm), claims).SignedString(key)
	if err != nil {
		// The library names the key's type, never its value.
		return nil, fmt.Errorf("sign the token: %w", err)
	}
	return token, nil
}

// maxJWTSeconds is a hundred years, past which a number is a mistake.
const maxJWTSeconds = 100 * 365 * 24 * 3600

func verifyJWT(written, parameters map[string]any, credential func() (map[string]string, error)) (any, error) {
	fields, err := credential()
	if err != nil {
		return nil, err
	}
	algorithm, key, err := jwtkey.Verifying(fields)
	if err != nil {
		return nil, fmt.Errorf("the JWT credential %w", err)
	}
	options := []jwt.ParserOption{jwt.WithValidMethods([]string{algorithm}), jwt.WithJSONNumber()}
	for name, option := range map[string]func(string) jwt.ParserOption{
		"issuer":   jwt.WithIssuer,
		"audience": func(audience string) jwt.ParserOption { return jwt.WithAudience(audience) },
	} {
		wanted := cryptoText(parameters[name], "")
		if wanted != "" {
			options = append(options, option(wanted))
		} else if expression.IsExpression(written[name]) {
			// Skipping the check would accept every token over a misspelt variable.
			return nil, fmt.Errorf("the %s to check for came out empty", name)
		}
	}
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(presentedJWT(parameters), claims, func(*jwt.Token) (any, error) { return key, nil }, options...); err != nil {
		return nil, jwtRefusal(err)
	}
	return jwtkey.Claims(claims), nil
}

// jwtRefusal says why a token was refused in words that never repeat it.
func jwtRefusal(err error) error {
	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return errors.New("the token has expired")
	case errors.Is(err, jwt.ErrTokenNotValidYet):
		return errors.New("the token is not valid yet")
	case errors.Is(err, jwt.ErrTokenInvalidIssuer):
		return errors.New("the token is from another issuer")
	case errors.Is(err, jwt.ErrTokenInvalidAudience):
		return errors.New("the token is for another audience")
	case errors.Is(err, jwt.ErrTokenRequiredClaimMissing):
		return errors.New("the token does not name the issuer or audience asked for")
	case errors.Is(err, jwt.ErrTokenMalformed):
		return errors.New("this is not a JSON Web Token")
	default:
		return errors.New("the token's signature is not valid")
	}
}

func presentedJWT(parameters map[string]any) string {
	token := strings.TrimSpace(textValue(parameters["token"], ""))
	if scheme, rest, found := strings.Cut(token, " "); found && strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(rest)
	}
	return token
}

// repeatsAKey reports whether an object in text names a member twice, at any
// depth. Reading one keeps the last, so a value written into the text without
// escaping could replace the claim before it.
func repeatsAKey(text string) bool {
	decoder := json.NewDecoder(strings.NewReader(text))
	type level struct {
		names map[string]bool
		value bool
	}
	var open []level
	for {
		token, err := decoder.Token()
		if err != nil {
			// The end, or no JSON at all, which reading the claims reports.
			return false
		}
		if closing, isDelimiter := token.(json.Delim); isDelimiter && (closing == '}' || closing == ']') {
			open = open[:len(open)-1]
			continue
		}
		if len(open) > 0 && open[len(open)-1].names != nil {
			at := &open[len(open)-1]
			if !at.value {
				name, _ := token.(string)
				if at.names[name] {
					return true
				}
				at.names[name], at.value = true, true
				continue
			}
			at.value = false
		}
		switch token {
		case json.Delim('{'):
			open = append(open, level{names: map[string]bool{}})
		case json.Delim('['):
			open = append(open, level{})
		}
	}
}
