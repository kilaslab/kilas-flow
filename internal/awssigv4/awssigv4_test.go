package awssigv4

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The vectors are AWS's own, from tests/aws-signing-test-suite/v4 of
// github.com/awslabs/aws-c-auth (Apache-2.0), the current home of the
// "Signature Version 4 test suite". Each is named after its directory there.
// They share one key, region, service and time, and give the path and query as
// they are sent, so they are signed below URL parsing, which would encode them.
var vectorTime = time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)

const (
	vectorSecret     = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
	vectorToken      = "6e86291e8372ff2a2260956d9b8aae1d763fbf315fa00fa31553b73ebf194267"
	vectorSTSToken   = "AQoDYXdzEPT//////////wEXAMPLEtc764bNrC9SAPBSM22wDOk4x4HIZ8j4FZTwdQWLWsKWHGBuFqwAeMicRXmxfpSPfIeoIYRqTflfKD8YUuwthAx7mSEI/qkPpKPi/kMcGdQrmGdeehM4IC1NtBmUpp2wUE8phUZampKsburEDy0KPkyQDYwT7WZ0wq5VSXDvp75YU9HFvlRd8Tx6q6fE8YQcHNVXAkiY9q6d+xo0rKwT38xVqr7ZD0u0iPPkUL64lIZbqBAz+scqKmlzm8FDrypNC9Yjc8fPOLn9FX9KSYvKTr4rvx3iSIlTJabIQwj2ICCR/oLxBA=="
	vectorHost       = "example.amazonaws.com"
	vectorBodyDigest = "9095672bbd1f56dfc5b65f3e153adc8731a4a654192329106275f4c7b24d0b6e"
)

func TestSignaturesMatchAWSsPublishedVectors(t *testing.T) {
	t.Parallel()
	for _, vector := range []struct {
		name, method, path, query string
		header                    http.Header
		body, signed, signature   string
	}{
		{name: "get-vanilla", method: "GET", path: "/",
			signed: "host;x-amz-date", signature: "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{name: "get-utf8", method: "GET", path: "/ሴ",
			signed: "host;x-amz-date", signature: "8318018e0b0f223aa2bbf98705b62bb787dc9c0e678f255a891fd03141be5d85"},
		{name: "get-space-normalized", method: "GET", path: "/example space/",
			signed: "host;x-amz-date", signature: "652487583200325589f1fba4c7e578f72c47cb61beeca81406b39ddec1366741"},
		{name: "get-vanilla-query-order-key-case", method: "GET", path: "/", query: "Param2=value2&Param1=value1",
			signed: "host;x-amz-date", signature: "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500"},
		{name: "get-vanilla-query-order-encoded", method: "GET", path: "/", query: "Param-3=Value3&Param=Value2&%E1%88%B4=Value1",
			signed: "host;x-amz-date", signature: "371d3713e185cc334048618a97f809c9ffe339c62934c032af5a0e595648fcac"},
		{name: "get-vanilla-utf8-query", method: "GET", path: "/", query: "ሴ=bar",
			signed: "host;x-amz-date", signature: "2cdec8eed098649ff3a119c94853b13c643bcf08f8b0a1d91e12c9027818dd04"},
		{name: "get-header-key-duplicate", method: "GET", path: "/", header: http.Header{"My-Header1": {"value2", "value2", "value1"}},
			signed: "host;my-header1;x-amz-date", signature: "c9d5ea9f3f72853aea855b47ea873832890dbdd183b4468f858259531a5138ea"},
		{name: "get-header-value-trim", method: "GET", path: "/", header: http.Header{"My-Header1": {" value1"}, "My-Header2": {` "a   b   c"`}},
			signed: "host;my-header1;my-header2;x-amz-date", signature: "acc3ed3afb60bb290fc8d2dd0098b9911fcaa05412b367055dee359757a9c736"},
		{name: "get-vanilla-with-session-token", method: "GET", path: "/", header: http.Header{"X-Amz-Security-Token": {vectorToken}},
			signed: "host;x-amz-date;x-amz-security-token", signature: "07ec1639c89043aa0e3e2de82b96708f198cceab042d4a97044c66dd9f74e7f8"},
		{name: "post-sts-header-before", method: "POST", path: "/", header: http.Header{"X-Amz-Security-Token": {vectorSTSToken}},
			signed: "host;x-amz-date;x-amz-security-token", signature: "85d96828115b5dc0cfc3bd16ad9e210dd772bbebba041836c64533a82be05ead"},
		{name: "post-x-www-form-urlencoded", method: "POST", path: "/", body: "Param1=value1",
			header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Content-Length": {"13"}, "X-Amz-Content-Sha256": {vectorBodyDigest}},
			signed: "content-length;content-type;host;x-amz-content-sha256;x-amz-date", signature: "d3875051da38690788ef43de4db0d8f280229d82040bfac253562e56c3f20e0b"},
	} {
		header := vector.header.Clone()
		if header == nil {
			header = http.Header{}
		}
		header.Set(dateHeader, vectorTime.Format(timeFormat))
		canonical, signed, err := canonicalRequest(vector.method, vectorHost, vector.path, vector.query, header, []byte(vector.body))
		if err != nil {
			t.Errorf("%s: %v", vector.name, err)
			continue
		}
		if signed != vector.signed {
			t.Errorf("%s: signed headers = %s, want %s", vector.name, signed, vector.signed)
		}
		got := signature(vectorSecret, stringToSign(canonical, vectorTime, "us-east-1", "service"), vectorTime, "us-east-1", "service")
		if got != vector.signature {
			t.Errorf("%s: signature = %s, want %s\ncanonical request:\n%s", vector.name, got, vector.signature, canonical)
		}
	}
}

func signedRequest(t *testing.T, target string, body string, credentials Credentials, at time.Time) *http.Request {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := Sign(request, []byte(body), credentials, "us-east-1", "service", at); err != nil {
		t.Fatalf("Sign() error = %v", err)
	}
	return request
}

func TestSignSetsTheHeadersOfThePublishedSTSVectorAndReplacesThemOnARetry(t *testing.T) {
	t.Parallel()
	key := Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: vectorSecret, SessionToken: vectorSTSToken}
	// The time is given in another zone: the signature is over UTC.
	request := signedRequest(t, "https://"+vectorHost+"/", "", key, vectorTime.In(time.FixedZone("WIB", 7*3600)))
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, " +
		"SignedHeaders=host;x-amz-date;x-amz-security-token, Signature=85d96828115b5dc0cfc3bd16ad9e210dd772bbebba041836c64533a82be05ead"
	if got := request.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization = %s\nwant %s", got, want)
	}
	if request.Header.Get("X-Amz-Date") != "20150830T123600Z" || request.Header.Get("X-Amz-Security-Token") != vectorSTSToken {
		t.Errorf("headers = %v, want the time and the session token sent", request.Header)
	}

	// Signed again a day later, with a key that has no token.
	key.SessionToken = ""
	if err := Sign(request, nil, key, "us-east-1", "service", vectorTime.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	fresh := signedRequest(t, "https://"+vectorHost+"/", "", key, vectorTime.Add(24*time.Hour))
	if got := request.Header.Get("Authorization"); got != fresh.Header.Get("Authorization") || !strings.Contains(got, "/20150831/") {
		t.Errorf("signed again = %s, want what a new request gets: %s", got, fresh.Header.Get("Authorization"))
	}
	if _, kept := request.Header["X-Amz-Security-Token"]; kept {
		t.Error("the earlier key's session token is still on the request")
	}
}

// A Bedrock model ID ends in :0 and an ARN holds slashes. Both are encoded in
// the path, and that encoded path is encoded again for the signature.
func TestAnEncodedPathIsEncodedASecondTimeForTheSignature(t *testing.T) {
	t.Parallel()
	segment := EscapePathSegment("arn:aws:bedrock:us-east-1:1:inference-profile/us.cohere.embed-v4:0")
	if want := "arn%3Aaws%3Abedrock%3Aus-east-1%3A1%3Ainference-profile%2Fus.cohere.embed-v4%3A0"; segment != want {
		t.Fatalf("EscapePathSegment() = %s, want %s", segment, want)
	}
	target, err := url.Parse("https://bedrock-runtime.us-east-1.amazonaws.com/model/" + EscapePathSegment("amazon.titan-embed-text-v2:0") + "/invoke")
	if err != nil {
		t.Fatal(err)
	}
	if target.EscapedPath() != "/model/amazon.titan-embed-text-v2%3A0/invoke" {
		t.Fatalf("sent path = %s, want the colon encoded", target.EscapedPath())
	}
	canonical, _, err := canonicalRequest("POST", target.Host, target.EscapedPath(), "", http.Header{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Split(canonical, "\n")[1]; line != "/model/amazon.titan-embed-text-v2%253A0/invoke" {
		t.Errorf("canonical path = %s, want the encoded path encoded again", line)
	}
}

func TestSignRefusesWhatItCannotSignFaithfully(t *testing.T) {
	t.Parallel()
	key := Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: vectorSecret}
	for _, path := range []string{"/model/../admin", "/model/./x", "/model//invoke"} {
		request := &http.Request{Method: "POST", URL: &url.URL{Scheme: "https", Host: vectorHost, Path: path}, Header: http.Header{}}
		if err := Sign(request, nil, key, "us-east-1", "service", vectorTime); err == nil {
			t.Errorf("Sign(%s) succeeded, want the path refused", path)
		}
	}
	for _, incomplete := range []Credentials{{}, {AccessKeyID: "AKID"}, {SecretAccessKey: "s", AccessKeyID: " "}} {
		request, _ := http.NewRequest("GET", "https://"+vectorHost+"/", nil)
		if err := Sign(request, nil, incomplete, "us-east-1", "service", vectorTime); err == nil || request.Header.Get("Authorization") != "" {
			t.Errorf("Sign(%+v) = %v, want an incomplete key refused", incomplete, err)
		}
	}
}

// A region is a label of the host a signed request goes to.
func TestCheckRegionAdmitsRegionCodesAndNothingThatCouldMoveTheHost(t *testing.T) {
	t.Parallel()
	for _, region := range []string{"us-east-1", "ap-southeast-3", "eu-central-2", "us-gov-west-1", "me-central-1", "mx-central-1", "il-central-1"} {
		if err := CheckRegion(region); err != nil {
			t.Errorf("CheckRegion(%s) = %v", region, err)
		}
	}
	for _, region := range []string{
		"", " us-east-1", "us-east-1 ", "US-EAST-1", "us-east", "useast1", "us-east-1.attacker.test", "attacker.test/", "attacker.test#",
		"us-east-1/", "us-east-1@attacker.test", "us-east-1:8443", "us-east-1\n", "us-east-1%2e", "us-east-1\\x", "../us-east-1", "*",
		"cn-north-1", "us-iso-east-1", "us-isob-east-1", "eusc-de-east-1", strings.Repeat("a", 5000),
	} {
		if err := CheckRegion(region); err == nil {
			t.Errorf("CheckRegion(%q) admitted it", region)
		} else if len(err.Error()) > 300 {
			t.Errorf("CheckRegion's error repeats %d bytes of what it was given", len(err.Error()))
		}
	}
}
