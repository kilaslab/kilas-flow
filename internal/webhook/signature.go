package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AuthHMAC is the API Endpoint node's signature authentication: the caller
// signs each request with a secret it shares with the endpoint's hmacAuth
// credential, and the endpoint recomputes the signature over the exact bytes
// it received.
const AuthHMAC = "hmacAuth"

// Defaults and bounds of the hmacAuth credential. The bounds are checked at
// request time as well as by the credential form, because a credential written
// through the API or imported from elsewhere reaches this code unchecked.
const (
	hmacDefaultHeader         = "X-Signature"
	hmacDefaultTolerance      = 300 * time.Second
	hmacMaxTolerance          = time.Hour
	hmacFieldSecret           = "secret"
	hmacFieldSignatureHeader  = "signatureHeader"
	hmacFieldAlgorithm        = "algorithm"
	hmacFieldTimestampHeader  = "timestampHeader"
	hmacFieldToleranceSeconds = "tolerance"
	hmacFieldSignedContent    = "signedContent"
	// hmacSignBody signs the body alone (with the timestamp, when there is
	// one); hmacSignRequest also signs the method and the request target, so
	// a signature names one call to one address.
	hmacSignBody               = "body"
	hmacSignRequest            = "request"
	errHMACSignatureMismatched = "The request signature does not match."
)

// verifyHMACSignature checks one request against an hmacAuth credential.
//
// The signature is over the raw body, so the body is read here — once, within
// the same byte limit readDelivery enforces — and put back for readDelivery to
// read again. When the credential names a timestamp header the signed message
// is "<timestamp>.<body>" and a timestamp outside the tolerance is refused:
// that is what stops a captured request being replayed later. The comparison
// is constant time, and every refusal is 401 with a reason the caller can act
// on and nothing about the secret.
//
// now is the clock the timestamp is judged against, passed in so a test can
// pin it without a package-level variable other tests would race on.
func (handler *Handler) verifyHMACSignature(r *http.Request, fields map[string]string, now time.Time) (int, error) {
	secret := fields[hmacFieldSecret]
	if secret == "" {
		return http.StatusInternalServerError, errors.New("This endpoint's signing credential has no secret.")
	}
	var newHash func() hash.Hash
	algorithm := strings.ToLower(strings.TrimSpace(fields[hmacFieldAlgorithm]))
	switch algorithm {
	case "", "sha256":
		algorithm, newHash = "sha256", sha256.New
	case "sha512":
		newHash = sha512.New
	default:
		// Refused rather than skipped: a credential naming a digest this
		// build cannot compute would otherwise publish an open endpoint.
		return http.StatusInternalServerError, errors.New("This endpoint's signing credential names an unsupported algorithm.")
	}
	tolerance, err := hmacTolerance(fields[hmacFieldToleranceSeconds])
	if err != nil {
		return http.StatusInternalServerError, err
	}
	signsRequest := false
	switch strings.ToLower(strings.TrimSpace(fields[hmacFieldSignedContent])) {
	case "", hmacSignBody:
	case hmacSignRequest:
		signsRequest = true
	default:
		// Refused for the reason an unknown algorithm is: guessing would
		// either open the endpoint or refuse every caller without saying why.
		return http.StatusInternalServerError, errors.New("This endpoint's signing credential names signed content that is not one of body or request.")
	}

	header := strings.TrimSpace(fields[hmacFieldSignatureHeader])
	if header == "" {
		header = hmacDefaultHeader
	}
	provided := strings.TrimSpace(r.Header.Get(header))
	if provided == "" {
		return http.StatusUnauthorized, fmt.Errorf("This endpoint requires a %s signature.", header)
	}

	timestampHeader := strings.TrimSpace(fields[hmacFieldTimestampHeader])
	timestamp := ""
	if timestampHeader != "" {
		timestamp = strings.TrimSpace(r.Header.Get(timestampHeader))
		if timestamp == "" {
			return http.StatusUnauthorized, fmt.Errorf("This endpoint requires a %s timestamp.", timestampHeader)
		}
		seconds, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil {
			return http.StatusUnauthorized, fmt.Errorf("The %s timestamp must be unix seconds.", timestampHeader)
		}
		drift := now.Sub(time.Unix(seconds, 0))
		if drift > tolerance || drift < -tolerance {
			return http.StatusUnauthorized, fmt.Errorf("The %s timestamp is outside the allowed window, so the request was refused as a possible replay.", timestampHeader)
		}
	}

	raw, status, err := handler.readSignedBody(r)
	if err != nil {
		return status, err
	}
	// Without a timestamp the signature is over the body alone, so every
	// request with an empty body carries the same signature: once one has been
	// seen it would open the endpoint to any method, path and query for as long
	// as the secret lasts. Senders that sign the body alone always send one.
	if timestampHeader == "" && len(raw) == 0 && !signsRequest {
		return http.StatusUnauthorized, errors.New("This endpoint's signature covers the body alone, so it needs a non-empty body: send one, or sign with a timestamp.")
	}

	mac := hmac.New(newHash, []byte(secret))
	if signsRequest {
		mac.Write([]byte(requestSigningPrefix(r, timestamp)))
	} else if timestampHeader != "" {
		mac.Write([]byte(timestamp))
		mac.Write([]byte{'.'})
	}
	mac.Write(raw)
	expected := hex.EncodeToString(mac.Sum(nil))

	// The digest may be bare or carry its algorithm, as GitHub's sha256=…
	// does. A prefix naming the other algorithm is a mismatch, not a hint.
	candidate := provided
	if name, digest, found := strings.Cut(provided, "="); found {
		if !strings.EqualFold(strings.TrimSpace(name), algorithm) {
			return http.StatusUnauthorized, errors.New(errHMACSignatureMismatched)
		}
		candidate = strings.TrimSpace(digest)
	}
	if !hmac.Equal([]byte(strings.ToLower(candidate)), []byte(expected)) {
		return http.StatusUnauthorized, errors.New(errHMACSignatureMismatched)
	}
	// The verified signature is withheld from the stored run by its
	// configured name, as header auth's secret is: a body-only signature is
	// valid for as long as the body is, so whoever reads the run must not be
	// able to send it again.
	withVerifiedHeader(r, header)
	if timestampHeader != "" {
		// A timestamped signature names one request, so the same one again
		// inside the window is answered as a duplicate rather than run.
		//
		// With a body, the digest alone names it: the body is what was signed
		// and what the workflow should act on, and the method, path and query
		// are not signed, so letting them into the name would let anyone
		// holding the request replay it under "?x=1". With an empty body the
		// digest covers only the timestamp, and two genuine calls in the same
		// second, such as GET /users/1 and GET /users/2, share it; there the
		// address must tell them apart, normalised so that reordering the
		// query or escaping the path does not make a new request.
		//
		// The window is twice the largest tolerance a credential may set, not
		// this one's: a timestamp is accepted that far either side of now, and
		// a tolerance raised after the claim must not reopen the request.
		//
		// A signature over the request already names its address, so there
		// the digest alone is the name, as it is with a body.
		withSignedDelivery(r, signedDeliveryID(expected, len(raw) == 0 && !signsRequest, r), 2*hmacMaxTolerance)
	}
	return 0, nil
}

// requestSigningPrefix is what a request-signing credential's signature covers
// ahead of the body: the timestamp when there is one, the method and the
// request target, each ended by a newline. None of them can hold a newline, so
// no bytes can move between them and the body without changing the digest:
//
//	<timestamp>\n<METHOD>\n<path>[?<query>]\n<body>
//
// The target is the one the request line carried, exactly as sent, so the
// caller signs the string it sends rather than a normalised form it would have
// to reproduce; a proxy that rewrites the path in front of KilasFlow has to
// leave it as the caller signed it.
func requestSigningPrefix(r *http.Request, timestamp string) string {
	var prefix strings.Builder
	if timestamp != "" {
		prefix.WriteString(timestamp)
		prefix.WriteByte('\n')
	}
	prefix.WriteString(strings.ToUpper(r.Method))
	prefix.WriteByte('\n')
	target := r.RequestURI
	if target == "" {
		// A request built in-process rather than read off the wire.
		target = r.URL.RequestURI()
	}
	prefix.WriteString(target)
	prefix.WriteByte('\n')
	return prefix.String()
}

// signedDelivery is the identifier a verified timestamped signature gives its
// request, and how long that identifier must be remembered.
type signedDelivery struct {
	id     string
	window time.Duration
}

type signedDeliveryKey struct{}

func withSignedDelivery(r *http.Request, id string, window time.Duration) {
	*r = *r.WithContext(context.WithValue(r.Context(), signedDeliveryKey{}, signedDelivery{id: id, window: window}))
}

func signedDeliveryFrom(r *http.Request) (signedDelivery, bool) {
	delivery, ok := r.Context().Value(signedDeliveryKey{}).(signedDelivery)
	return delivery, ok
}

// signedDeliveryID hashes the expected digest, and for an empty body the
// request's normalised method, path and query, rather than storing the digest:
// the claim table is readable by operators, and a stored signature is a request
// someone could send again once its claim expires. A SHA-256 is 64 hex
// characters whatever the algorithm, inside the column's 128.
func signedDeliveryID(expected string, emptyBody bool, r *http.Request) string {
	parts := []string{expected}
	if emptyBody {
		parts = append(parts, strings.ToUpper(r.Method), r.URL.Path, r.URL.Query().Encode())
	}
	sum := sha256.New()
	for _, part := range parts {
		sum.Write([]byte(part))
		sum.Write([]byte{0})
	}
	return "hmac:" + hex.EncodeToString(sum.Sum(nil))
}

// hmacTolerance reads the credential's tolerance in whole seconds, the
// default when unset.
func hmacTolerance(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return hmacDefaultTolerance, nil
	}
	// The bounds are checked on the number before it becomes a Duration,
	// which would wrap a large value round into a small or negative one.
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds < 1 || seconds > hmacMaxTolerance.Seconds() || seconds != float64(int64(seconds)) {
		return 0, errors.New("This endpoint's signing credential has a tolerance outside 1 to 3600 seconds.")
	}
	return time.Duration(seconds) * time.Second, nil
}

// readSignedBody reads the body a signature is computed over and puts it back
// so readDelivery sees the same bytes. The limit is readDelivery's, so a body
// too large to run on is refused here with the same answer, before any
// hashing. An upload may be larger; see readSignedUpload.
func (handler *Handler) readSignedBody(r *http.Request) ([]byte, int, error) {
	if r.Body == nil {
		return nil, 0, nil
	}
	upload := arrivalOf(r)
	if upload != nil {
		if err := upload.begin(r.Context()); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
	}
	raw, more, err := readWhole(r, handler.limits.MaxBodyBytes)
	if refusal, refused := refusalOf(err); refused {
		return nil, refusal.status, refusal
	}
	if err != nil && upload != nil {
		refusal := unreadable(err)
		return nil, refusal.status, refusal
	}
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("The request body could not be read.")
	}
	if more {
		if upload != nil {
			return handler.readSignedUpload(r, upload, raw)
		}
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("The request body exceeds the %d byte limit.", handler.limits.MaxBodyBytes)
	}
	_ = r.Body.Close()
	r.Body = &wholeBody{Reader: bytes.NewReader(raw), raw: raw}
	return raw, 0, nil
}
