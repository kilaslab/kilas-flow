// Package awssigv4 signs HTTP requests with AWS Signature Version 4, so a node
// can call an AWS API without the AWS SDK.
//
// It is written from AWS's public description of the algorithm ("Create a
// signed AWS API request" in the IAM User Guide) and tested against the
// vectors AWS publishes. It signs a request whose whole body is in memory and
// carries the signature in the Authorization header, which is all a JSON or
// form API needs. It does not presign URLs and it does not sign for Amazon S3,
// whose canonical path is encoded once rather than twice.
package awssigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	algorithm  = "AWS4-HMAC-SHA256"
	terminator = "aws4_request"
	timeFormat = "20060102T150405Z"
	dateFormat = "20060102"

	dateHeader  = "X-Amz-Date"
	tokenHeader = "X-Amz-Security-Token"
)

// Credentials are one AWS access key. SessionToken is set for the temporary
// keys AWS STS issues and empty for an IAM user's own.
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// regionPattern is an AWS region code: a two-letter area, one or more words
// and a number, as in us-east-1, ap-southeast-2 or us-gov-west-1.
var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]{2,12}){1,2}-[0-9]{1,2}$`)

// otherDomainRegions prefix the regions whose services do not answer under
// amazonaws.com: China's and the isolated ones.
var otherDomainRegions = []string{"cn-", "us-iso-", "us-isob-", "us-isof-", "eu-isoe-"}

// CheckRegion refuses text that is not the code of a region served under
// amazonaws.com. A region becomes a label of the host a request goes to, so
// this is what keeps it from naming another host: nothing it admits holds a
// dot, a slash, an @ or any other character that ends a label.
func CheckRegion(region string) error {
	if !regionPattern.MatchString(region) {
		return fmt.Errorf("%q is not an AWS region code, such as us-east-1", clip(region))
	}
	for _, prefix := range otherDomainRegions {
		if strings.HasPrefix(region, prefix) {
			return fmt.Errorf("the AWS region %s is not supported: its services do not answer under amazonaws.com", region)
		}
	}
	return nil
}

func clip(text string) string {
	if len(text) > 60 {
		return text[:60] + "…"
	}
	return text
}

// EscapePathSegment encodes one path segment the way AWS defines it: every
// byte but A-Z a-z 0-9 - . _ ~ becomes %XX. url.PathEscape leaves a colon,
// among others, as it is.
func EscapePathSegment(segment string) string { return escape(segment, false) }

func escape(text string, keepSlash bool) string {
	const digits = "0123456789ABCDEF"
	var out strings.Builder
	out.Grow(len(text))
	for index := 0; index < len(text); index++ {
		char := text[index]
		switch {
		case char >= 'A' && char <= 'Z', char >= 'a' && char <= 'z', char >= '0' && char <= '9',
			char == '-', char == '.', char == '_', char == '~', keepSlash && char == '/':
			out.WriteByte(char)
		default:
			out.WriteByte('%')
			out.WriteByte(digits[char>>4])
			out.WriteByte(digits[char&15])
		}
	}
	return out.String()
}

// Sign signs request for one service in one region, as of now, and sets its
// X-Amz-Date, X-Amz-Security-Token and Authorization headers. body is exactly
// what the request will send.
//
// Every header already on the request is signed, so one a proxy may rewrite
// (Accept, User-Agent) is set after signing or not at all. Signing the same
// request again, for a retry, replaces the earlier signature.
func Sign(request *http.Request, body []byte, credentials Credentials, region, service string, now time.Time) error {
	if strings.TrimSpace(credentials.AccessKeyID) == "" || strings.TrimSpace(credentials.SecretAccessKey) == "" {
		return fmt.Errorf("an AWS access key ID and secret access key are both required")
	}
	host := request.Host
	if host == "" {
		host = request.URL.Host
	}
	request.Header.Del("Authorization")
	request.Header.Set(dateHeader, now.UTC().Format(timeFormat))
	if credentials.SessionToken != "" {
		request.Header.Set(tokenHeader, credentials.SessionToken)
	} else {
		request.Header.Del(tokenHeader)
	}
	canonical, signed, err := canonicalRequest(request.Method, host, request.URL.EscapedPath(), request.URL.RawQuery, request.Header, body)
	if err != nil {
		return err
	}
	stamp := now.UTC()
	request.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		algorithm, credentials.AccessKeyID, credentialScope(stamp, region, service), signed,
		signature(credentials.SecretAccessKey, stringToSign(canonical, stamp, region, service), stamp, region, service)))
	return nil
}

// canonicalRequest is step one of the algorithm, with the list of signed
// headers it names. path is the path as it is sent, already percent-encoded;
// it is encoded a second time here, as every service but S3 expects, so the
// %3A a colon was sent as is signed as %253A.
func canonicalRequest(method, host, path, rawQuery string, header http.Header, body []byte) (canonical, signed string, err error) {
	if path == "" {
		path = "/"
	}
	// AWS signs a normalised path. Refusing one that would change under
	// normalisation says the same thing without a second reading of it.
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for index, segment := range segments {
		if segment == "." || segment == ".." || (segment == "" && index < len(segments)-1) {
			return "", "", fmt.Errorf("the request path has an empty or relative segment, which cannot be signed")
		}
	}
	names := []string{"host"}
	values := map[string]string{"host": canonicalValue([]string{host})}
	for name, list := range header {
		lower := strings.ToLower(name)
		if lower == "host" || lower == "authorization" {
			continue
		}
		names = append(names, lower)
		values[lower] = canonicalValue(list)
	}
	sort.Strings(names)
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name + ":" + values[name] + "\n")
	}
	query, err := canonicalQuery(rawQuery)
	if err != nil {
		return "", "", err
	}
	signed = strings.Join(names, ";")
	return strings.Join([]string{method, escape(path, true), query, headers.String(), signed, hexDigest(body)}, "\n"), signed, nil
}

// canonicalValue trims each value and folds the runs of spaces inside it.
func canonicalValue(list []string) string {
	folded := make([]string, len(list))
	for index, value := range list {
		folded[index] = strings.Join(strings.Fields(value), " ")
	}
	return strings.Join(folded, ",")
}

// canonicalQuery sorts the parameters by encoded name, then encoded value.
func canonicalQuery(rawQuery string) (string, error) {
	if rawQuery == "" {
		return "", nil
	}
	type pair struct{ name, value string }
	var pairs []pair
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		plainName, err := unescape(name)
		if err != nil {
			return "", err
		}
		plainValue, err := unescape(value)
		if err != nil {
			return "", err
		}
		pairs = append(pairs, pair{escape(plainName, false), escape(plainValue, false)})
	}
	sort.Slice(pairs, func(left, right int) bool {
		if pairs[left].name != pairs[right].name {
			return pairs[left].name < pairs[right].name
		}
		return pairs[left].value < pairs[right].value
	})
	encoded := make([]string, len(pairs))
	for index, item := range pairs {
		encoded[index] = item.name + "=" + item.value
	}
	return strings.Join(encoded, "&"), nil
}

func unescape(text string) (string, error) {
	// A plus is a literal plus to AWS, not the space a form decoder reads.
	plain, err := url.PathUnescape(text)
	if err != nil {
		return "", fmt.Errorf("the request query is not percent-encoded correctly")
	}
	return plain, nil
}

func credentialScope(now time.Time, region, service string) string {
	return strings.Join([]string{now.Format(dateFormat), region, service, terminator}, "/")
}

func stringToSign(canonical string, now time.Time, region, service string) string {
	return strings.Join([]string{algorithm, now.Format(timeFormat), credentialScope(now, region, service), hexDigest([]byte(canonical))}, "\n")
}

func signature(secret, toSign string, now time.Time, region, service string) string {
	key := mac([]byte("AWS4"+secret), now.Format(dateFormat))
	key = mac(key, region)
	key = mac(key, service)
	key = mac(key, terminator)
	return hex.EncodeToString(mac(key, toSign))
}

func mac(key []byte, text string) []byte {
	hash := hmac.New(sha256.New, key)
	hash.Write([]byte(text))
	return hash.Sum(nil)
}

func hexDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
