package credentials_test

// FEAT-gt1dor: the AWS access key credential.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/awssigv4"
	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func awsRecord(more ...string) credentials.Record {
	fields := map[string]string{"region": "eu-central-1", "accessKeyId": "AKIDEXAMPLE", "secretAccessKey": "top/secret+key", "sessionToken": "session//token=="}
	for index := 0; index+1 < len(more); index += 2 {
		fields[more[index]] = more[index+1]
	}
	return credentials.Record{Type: credentials.AWSCredentialType, Fields: fields}
}

// The scope is two named hosts: anyone can own another under amazonaws.com.
func TestAnAWSKeyIsScopedToItsRegionsTwoServices(t *testing.T) {
	t.Parallel()
	record := awsRecord()
	if got, want := record.EffectiveDomains(), []string{"bedrock-runtime.eu-central-1.amazonaws.com", "sts.eu-central-1.amazonaws.com"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("EffectiveDomains() = %v, want %v", got, want)
	}
	for _, host := range []string{"bucket.s3.eu-central-1.amazonaws.com", "abc.execute-api.eu-central-1.amazonaws.com", "bedrock-runtime.us-east-1.amazonaws.com"} {
		if record.AllowsHost(host) {
			t.Errorf("AllowsHost(%s) = true", host)
		}
	}
	for _, region := range []string{"attacker.test/", "*", "a.b", "x@y"} {
		if got := awsRecord("region", region).EffectiveDomains(); len(got) == 0 {
			t.Errorf("region %q left the key unscoped", region)
		} else if awsRecord("region", region).AllowsHost("attacker.test") || awsRecord("region", region).AllowsHost("bedrock-runtime.us-east-1.amazonaws.com") {
			t.Errorf("region %q widened the scope to %v", region, got)
		}
	}
	definition, _ := credentials.Default().Get(credentials.AWSCredentialType)
	if !reflect.DeepEqual(definition.Secrets, []string{"secretAccessKey", "sessionToken"}) {
		t.Errorf("Secrets = %v", definition.Secrets)
	}
}

// A generic request has no service to sign for, so none is signed, and the key
// is not placed some other way.
func TestAnAWSKeyDoesNotSignAGenericRequest(t *testing.T) {
	t.Parallel()
	definition, _ := credentials.Default().Get(credentials.AWSCredentialType)
	request, _ := http.NewRequest(http.MethodGet, "https://sts.eu-central-1.amazonaws.com/", nil)
	if err := credentials.ApplyAuthentication(request, definition, awsRecord().Fields); err == nil || len(request.Header) != 0 || definition.SignsAnyRequest() {
		t.Errorf("ApplyAuthentication() = %v with headers %v, want it refused", err, request.Header)
	}
}

func TestTheAWSTestAsksSTSWhoseKeyItIs(t *testing.T) {
	t.Parallel()
	status, answer := http.StatusOK, `<GetCallerIdentityResponse/>`
	var hits atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || string(body) != "Action=GetCallerIdentity&Version=2011-06-15" {
			t.Errorf("probe = %s %q", r.Method, body)
		}
		if got := r.Header.Get("Authorization"); !strings.Contains(got, "/eu-central-1/sts/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token,") {
			t.Errorf("Authorization = %s, want a signature for STS in the credential's region", got)
		}
		if status == http.StatusFound {
			w.Header().Set("Location", "/again")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	definition, _ := credentials.Default().Get(credentials.AWSCredentialType)
	if definition.Test == nil || definition.Test.URL != "https://sts.{{ region }}.amazonaws.com/" {
		t.Fatalf("Test = %+v, want STS in the credential's region", definition.Test)
	}
	probe := definition
	probe.Test = &credentials.TestRequest{Method: http.MethodPost, URL: server.URL + "/"}
	run := func(record credentials.Record) (string, error) {
		record.AllowedDomains = append(record.AllowedDomains, "127.0.0.1")
		return credentials.RunTest(context.Background(), probe, record, record.Fields, endpointPolicy(t, server.URL))
	}
	if detail, err := run(awsRecord()); err != nil || !strings.Contains(detail, "accepted") {
		t.Fatalf("200 gave (%q, %v)", detail, err)
	}
	status = http.StatusForbidden
	answer = `<ErrorResponse><Error><Code>SignatureDoesNotMatch</Code><Message>x-amz-security-token:session//token==</Message></Error></ErrorResponse>`
	if _, err := run(awsRecord()); err == nil || !strings.Contains(err.Error(), "status 403, SignatureDoesNotMatch") || strings.Contains(err.Error(), "session//") {
		t.Errorf("403 gave %v, want AWS's code and not its message", err)
	}
	status = http.StatusFound
	before := hits.Load()
	if _, err := run(awsRecord()); err == nil || hits.Load() != before+1 {
		t.Errorf("a redirect gave %v after %d requests, want it left alone", err, hits.Load()-before)
	}
	// Refused before anything is sent: a region that is not one, half a key,
	// and the real host outside the credential's domains.
	before = hits.Load()
	for name, record := range map[string]credentials.Record{
		"region": awsRecord("region", "attacker.test/"), "no secret": awsRecord("secretAccessKey", " "),
	} {
		if _, err := run(record); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
	if _, err := credentials.RunTest(context.Background(), probe, awsRecord(), awsRecord().Fields, endpointPolicy(t, server.URL)); err == nil || !strings.Contains(err.Error(), "not allowed to reach") {
		t.Errorf("a host outside the domains gave %v", err)
	}
	if hits.Load() != before {
		t.Error("a refused test still sent a request")
	}
}

func TestParseAWSReadsAPastedKeyAndNamesWhatIsWrong(t *testing.T) {
	t.Parallel()
	key, region, err := credentials.ParseAWS(map[string]string{"region": " ", "accessKeyId": " AKID\n", "secretAccessKey": " s/k \n"})
	if err != nil || region != "us-east-1" || key != (awssigv4.Credentials{AccessKeyID: "AKID", SecretAccessKey: "s/k"}) {
		t.Errorf("ParseAWS() = %+v, %q, %v", key, region, err)
	}
	for _, record := range []credentials.Record{awsRecord("accessKeyId", "AK/ID"), awsRecord("accessKeyId", "a b"), awsRecord("sessionToken", "a\nb"), awsRecord("region", "cn-north-1")} {
		if _, _, err := credentials.ParseAWS(record.Fields); err == nil || strings.Contains(err.Error(), "top/secret") {
			t.Errorf("ParseAWS(%v) = %v, want it refused without the secret", record.Fields["accessKeyId"], err)
		}
	}
}
