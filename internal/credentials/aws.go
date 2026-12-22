package credentials

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awssigv4"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// An AWS access key is never sent: a request carries a signature made with it,
// good for that request, that service and a few minutes. So the type cannot
// sign a request it is handed with no service named, and only a node that knows
// its service (Embeddings AWS Bedrock) uses it.

const (
	// AWSCredentialType is n8n's ID for the same credential, so an imported
	// node that names `aws` lands on this type.
	AWSCredentialType = "aws"

	// The field keys, n8n's own.
	AWSRegionField       = "region"
	AWSAccessKeyIDField  = "accessKeyId"
	AWSSecretKeyField    = "secretAccessKey"
	AWSSessionTokenField = "sessionToken"

	awsDefaultRegion = "us-east-1"
	awsDomain        = ".amazonaws.com"

	// awsIdentityBody asks AWS STS whose key signed the request. It needs no
	// IAM permission, so a key that is valid passes whatever it may do.
	awsIdentityBody = "Action=GetCallerIdentity&Version=2011-06-15"
)

func awsType() Type {
	return Type{
		ID: AWSCredentialType, DisplayName: "AWS",
		Description: "An AWS IAM access key and the region it is used in, for the Embeddings AWS Bedrock node.",
		Properties: []property.PropertyDefinition{
			{
				Key: AWSRegionField, Label: "Region", Kind: property.KindString, Default: awsDefaultRegion,
				Description: "The region's code, such as us-east-1 or eu-central-1. Each region serves its own set of Bedrock models. " +
					"China's regions are not supported.",
			},
			{
				Key: AWSAccessKeyIDField, Label: "Access key ID", Kind: property.KindString, Required: true,
				Description: "The key's public half, in the form AKIA… or, for a temporary key, ASIA….",
			},
			{
				Key: AWSSecretKeyField, Label: "Secret access key", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Signs each request on this server and is never sent.",
			},
			{
				Key: AWSSessionTokenField, Label: "Session token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Only for a temporary key issued by AWS STS, which stops working when the token expires. Leave it empty otherwise.",
			},
		},
		Secrets:      []string{AWSSecretKeyField, AWSSessionTokenField},
		Authenticate: &Authentication{Placement: PlacementAWSSigV4},
		Test:         &TestRequest{Method: http.MethodPost, URL: "https://sts.{{ region }}.amazonaws.com/"},
		// The two services a request is signed for, in the credential's own
		// region. Not *.amazonaws.com: anyone can own a host under it, such as
		// an S3 bucket's.
		DefaultDomainsFrom:     AWSRegionField,
		DefaultDomainsPrefixes: []string{"bedrock-runtime.", "sts."},
		DefaultDomainsSuffix:   awsDomain,
	}
}

// ParseAWS reads an aws credential's fields: the key to sign with and the
// region, checked, that its hosts are in. Its errors never repeat the secret.
func ParseAWS(fields map[string]string) (awssigv4.Credentials, string, error) {
	region := strings.ToLower(strings.TrimSpace(fields[AWSRegionField]))
	if region == "" {
		region = awsDefaultRegion
	}
	if err := awssigv4.CheckRegion(region); err != nil {
		return awssigv4.Credentials{}, "", err
	}
	key := awssigv4.Credentials{
		AccessKeyID:     strings.TrimSpace(fields[AWSAccessKeyIDField]),
		SecretAccessKey: strings.TrimSpace(fields[AWSSecretKeyField]),
		SessionToken:    strings.TrimSpace(fields[AWSSessionTokenField]),
	}
	if key.AccessKeyID == "" || key.SecretAccessKey == "" {
		return awssigv4.Credentials{}, "", errors.New("the AWS access key ID and secret access key are both required")
	}
	if strings.ContainsAny(key.AccessKeyID, " /,=\r\n\t") {
		return awssigv4.Credentials{}, "", errors.New("the AWS access key ID is not one: it is letters and digits only")
	}
	if strings.ContainsAny(key.SessionToken, " \r\n\t") {
		return awssigv4.Credentials{}, "", errors.New("the AWS session token has a space or line break inside it")
	}
	return key, region, nil
}

var awsErrorCode = regexp.MustCompile(`<Code>([A-Za-z.]{1,60})</Code>`)

// runAWSTest is the Test button for an aws credential: ask STS, in the
// credential's region, whose key this is.
func runAWSTest(ctx context.Context, credentialType Type, record Record, fields map[string]string, policy safehttp.Policy) (string, error) {
	fields = credentialType.WithDefaults(fields)
	key, region, err := ParseAWS(fields)
	if err != nil {
		return "", err
	}
	target, err := url.Parse(strings.ReplaceAll(credentialType.Test.URL, "{{ region }}", region))
	if err != nil || target.Hostname() == "" {
		return "", fmt.Errorf("the test URL is not a valid URL")
	}
	if !record.AllowsHost(target.Hostname()) {
		return "", fmt.Errorf("this credential is not allowed to reach %s", target.Hostname())
	}
	if err := policy.CheckURL(target); err != nil {
		return "", fmt.Errorf("the test URL is not allowed by this deployment's outbound policy: %w", err)
	}
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.NoRedirects()), http.MethodPost, target.String(), strings.NewReader(awsIdentityBody))
	if err != nil {
		return "", fmt.Errorf("the test request could not be built")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	if err := awssigv4.Sign(request, []byte(awsIdentityBody), key, region, "sts", time.Now()); err != nil {
		return "", err
	}
	response, err := safehttp.NewClient(policy).Do(request)
	if err != nil {
		return "", fmt.Errorf("AWS could not be reached in %s", region)
	}
	defer response.Body.Close()
	body, _, _ := policy.ReadBody(response.Body)
	if response.StatusCode == http.StatusOK {
		return "AWS accepted the access key. Whether it may call a Bedrock model depends on its IAM policy", nil
	}
	// Only the error's code is read: the message of a signature mismatch
	// repeats the request, session token included.
	code := ""
	if found := awsErrorCode.FindSubmatch(body); found != nil {
		code = ", " + string(found[1])
	}
	return "", fmt.Errorf("AWS refused the access key (status %d%s)", response.StatusCode, code)
}
