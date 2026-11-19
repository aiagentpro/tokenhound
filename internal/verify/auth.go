package verify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Auth scheme names (registry verify.auth.scheme).
const (
	schemeBearer   = "bearer"
	schemeHeader   = "header"
	schemeQuery    = "query"
	schemeBasic    = "basic"
	schemeAzureKey = "azure-key"
	schemeGCPKey   = "gcp-key"
	schemeSigV4    = "aws-sigv4"
)

// Header names fixed by the azure-key and gcp-key schemes.
const (
	azureKeyHeader = "api-key"
	gcpKeyHeader   = "x-goog-api-key"
)

// credential is the revealed material handed to an auth scheme. It exists only inside
// one verify call and is never stored, cached or logged.
type credential struct {
	// key is the primary part (or the whole key of a single-part credential).
	key string
	// parts holds every part by registry part name (empty for a single-part key).
	parts map[string]string
}

// SigV4 credential part names (the aws provider declares them in this form).
const (
	partAccessKeyID     = "access_key_id"
	partSecretAccessKey = "secret_access_key"
)

// applyAuth signs req with scheme a. It returns false, leaving req unsent, for an
// unknown scheme, a header or query scheme without a name, or credentials the scheme
// cannot use. now is the signing time of aws-sigv4.
func applyAuth(req *http.Request, a registry.Auth, cr credential, now time.Time) bool {
	if cr.key == "" && a.Scheme != schemeSigV4 {
		return false
	}
	switch a.Scheme {
	case schemeBearer:
		req.Header.Set("Authorization", "Bearer "+cr.key)
	case schemeHeader:
		if a.Name == "" {
			return false
		}
		req.Header.Set(a.Name, cr.key)
	case schemeQuery:
		if a.Name == "" {
			return false
		}
		q := req.URL.Query()
		q.Set(a.Name, cr.key)
		req.URL.RawQuery = q.Encode()
	case schemeBasic:
		req.SetBasicAuth(cr.key, "")
	case schemeAzureKey:
		req.Header.Set(azureKeyHeader, cr.key)
	case schemeGCPKey:
		req.Header.Set(gcpKeyHeader, cr.key)
	case schemeSigV4:
		return signSigV4(req, cr.parts[partAccessKeyID], cr.parts[partSecretAccessKey], now)
	default:
		return false
	}
	return true
}

// supportedScheme reports whether a names an auth scheme this build implements, with
// the name its scheme needs.
func supportedScheme(a registry.Auth) bool {
	switch a.Scheme {
	case schemeBearer, schemeBasic, schemeAzureKey, schemeGCPKey, schemeSigV4:
		return true
	case schemeHeader, schemeQuery:
		return a.Name != ""
	}
	return false
}

// amazonHost splits "<service>.<region>.amazonaws.com".
var amazonHost = regexp.MustCompile(`^([a-z0-9-]+)\.([a-z0-9-]+)\.amazonaws\.com$`)

// signSigV4 signs req (GET, no body) with AWS Signature Version 4: service and region
// come from the host "<service>.<region>.amazonaws.com", the payload hash is the hash
// of the empty string and the signed headers are host and x-amz-date.
func signSigV4(req *http.Request, accessKeyID, secretAccessKey string, now time.Time) bool {
	m := amazonHost.FindStringSubmatch(strings.ToLower(req.URL.Hostname()))
	if m == nil || accessKeyID == "" || secretAccessKey == "" || req.Method != http.MethodGet {
		return false
	}
	sigV4(req, accessKeyID, secretAccessKey, m[1], m[2], now)
	return true
}

const (
	sigV4Algorithm = "AWS4-HMAC-SHA256"
	sigV4Signed    = "host;x-amz-date"
	sigV4DateFmt   = "20060102T150405Z"
	sigV4DayFmt    = "20060102"
)

// emptyPayloadHash is the hex SHA-256 of the empty payload.
var emptyPayloadHash = hexSum(nil)

// sigV4 sets X-Amz-Date and Authorization on req.
func sigV4(req *http.Request, accessKeyID, secretAccessKey, service, region string, now time.Time) {
	now = now.UTC()
	stamp, day := now.Format(sigV4DateFmt), now.Format(sigV4DayFmt)
	host := strings.ToLower(req.URL.Host)
	canonical := strings.Join([]string{
		req.Method,
		canonicalPath(req.URL),
		canonicalQuery(req.URL),
		"host:" + host + "\nx-amz-date:" + stamp + "\n",
		sigV4Signed,
		emptyPayloadHash,
	}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	toSign := sigV4Algorithm + "\n" + stamp + "\n" + scope + "\n" + hexSum([]byte(canonical))
	k := hmacSum([]byte("AWS4"+secretAccessKey), day)
	k = hmacSum(k, region)
	k = hmacSum(k, service)
	k = hmacSum(k, "aws4_request")
	sig := hex.EncodeToString(hmacSum(k, toSign))
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("Authorization", sigV4Algorithm+" Credential="+accessKeyID+"/"+scope+
		", SignedHeaders="+sigV4Signed+", Signature="+sig)
}

func hexSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hmacSum(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// canonicalPath is the URI-encoded path, encoded twice as for every service but S3.
func canonicalPath(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	return awsEncode(p, true)
}

// canonicalQuery sorts the query parameters by name and value and encodes them.
func canonicalQuery(u *url.URL) string {
	q := u.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			pairs = append(pairs, awsEncode(k, false)+"="+awsEncode(v, false))
		}
	}
	return strings.Join(pairs, "&")
}

// awsEncode percent-encodes every byte except the unreserved set (and "/" when
// keepSlash).
func awsEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~', c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}
	return b.String()
}
