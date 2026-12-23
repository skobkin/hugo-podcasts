// Package bucket publishes verified files to an S3 bucket. It never replaces or
// deletes an object. Its errors and differences never repeat what the SDK or the
// service said, because those texts may hold secrets.
package bucket

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/logging"
)

const (
	digestName      = "podcasts-sha256"
	defaultCheckKey = ".hugo-podcasts/write-check"
	maxAttempts     = 5 // of one request
	// The first pause is up to this long, and each further one up to twice as
	// long. The SDK's default of 50 ms would not outlast a short network failure.
	retryDelay = time.Second

	credentialsTimeout = 2 * time.Minute // they may come from another service
)

// Variables so that tests do not have to wait.
var (
	retryBackoff retry.BackoffDelayer // of the SDK; nil means exponential, from retryDelay
	restartPause = time.Second        // before an object is started again
)

// Settings say where to publish. Everything else, above all the credentials,
// comes from the standard AWS environment and profile.
type Settings struct {
	Bucket, Region, Endpoint string
	PathStyle                bool
	CheckKey                 string
}

// Bucket is a bucket of a service.
type Bucket struct {
	client    *s3.Client
	name      string
	checkKey  string
	found     bool // an answer has shown that the bucket is there
	leftovers []string
}

// Open loads the SDK's standard configuration. It makes no request to the bucket.
// Credentials for objects only may not look up the bucket itself, so Stat finds
// out whether it is there.
func Open(ctx context.Context, s Settings) (*Bucket, error) {
	if s.Bucket == "" {
		return nil, errors.New("no bucket is named; set --bucket")
	}
	if s.Endpoint != "" {
		if err := checkEndpoint(s.Endpoint); err != nil {
			return nil, err
		}
	}
	load := []func(*config.LoadOptions) error{config.WithLogger(logging.Nop{})}
	if s.Region != "" {
		load = append(load, config.WithRegion(s.Region))
	}
	cfg, err := config.LoadDefaultConfig(ctx, load...)
	if err != nil {
		return nil, configError(ctx, err)
	}
	if cfg.Region == "" {
		return nil, errors.New("no region is configured; set --region or AWS_REGION")
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if s.Endpoint != "" {
			o.BaseEndpoint = aws.String(s.Endpoint)
		}
		// An http endpoint is on this machine, but a subdomain of localhost may
		// be resolved elsewhere or go through a proxy.
		plain := o.BaseEndpoint != nil && strings.HasPrefix(strings.ToLower(*o.BaseEndpoint), "http:")
		o.UsePathStyle = s.PathStyle || plain
		o.Logger = logging.Nop{}
		o.ClientLogMode = 0
		// Some services reject the checksum trailers that the SDK adds by
		// default, whatever the environment says.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		o.RetryMaxAttempts = 0
		o.Retryer = retry.NewStandard(func(r *retry.StandardOptions) {
			r.MaxAttempts = maxAttempts
			r.BaseDelay = retryDelay
			r.Backoff = retryBackoff
		})
		// Certificates from AWS_CA_BUNDLE are in the transport.
		transport := awshttp.NewBuildableClient().GetTransport()
		if c, ok := o.HTTPClient.(*awshttp.BuildableClient); ok {
			transport = c.GetTransport()
		}
		o.HTTPClient = &http.Client{
			Transport: watchdog{transport},
			// A redirect could lead the session token to an address that
			// checkEndpoint would refuse.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	})
	// The environment or a profile may name the endpoint too.
	if e := client.Options().BaseEndpoint; e != nil {
		if err := checkEndpoint(*e); err != nil {
			return nil, err
		}
	}
	// Once here, so that missing credentials give one clear message.
	if cfg.Credentials == nil {
		return nil, credentialsError(ctx)
	}
	limited, cancel := context.WithTimeout(ctx, credentialsTimeout)
	defer cancel()
	if _, err := cfg.Credentials.Retrieve(limited); err != nil {
		return nil, credentialsError(limited)
	}

	b := &Bucket{client: client, name: s.Bucket, checkKey: s.CheckKey}
	if b.checkKey == "" {
		b.checkKey = defaultCheckKey
	}
	return b, nil
}

// checkEndpoint accepts https, and http only for this machine. The messages do
// not repeat the URL, which may hold a password.
func checkEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	switch {
	case err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "":
		return errors.New("the endpoint must be an absolute http or https URL")
	case u.User != nil:
		return errors.New("the endpoint must not contain a user name or password; use the standard AWS credentials")
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#"):
		return errors.New("the endpoint must not have a query or fragment")
	case u.Path != "" && u.Path != "/":
		return errors.New("the endpoint must not have a path")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return errors.New("an http endpoint is allowed only on this machine (localhost, 127.0.0.0/8 or ::1); use https")
	}
	return nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// Object is what we would write.
type Object struct {
	Key, ContentType, CacheControl string
	Digest                         string // hex SHA-256
	Size                           int64
}

func (o Object) metadata() map[string]string { return map[string]string{digestName: o.Digest} }

// State says how the stored object compares with ours.
type State int

// The states of a key.
const (
	Absent State = iota
	Same
	Different
)

// find makes sure that the bucket is there, after a HEAD has not found key. The
// answer to a HEAD has no body, so it is the same for a missing bucket or a wrong
// endpoint. The answer to a GET names what is missing.
func (b *Bucket) find(ctx context.Context, key string) error {
	out, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.name, Key: &key})
	if err == nil { // another publisher has just written it; a HEAD must confirm that
		out.Body.Close()
		return nil
	}
	if api, ok := errors.AsType[smithy.APIError](err); ok && api.ErrorCode() == "NoSuchKey" {
		b.found = true
		return nil
	}
	e := translate(ctx, fmt.Sprintf("looking for bucket %q", b.name), err)
	switch {
	case e.code == "NoSuchBucket":
		e.msg += "; this tool does not create buckets"
	case e.status == http.StatusNotFound:
		e.msg += ", and the answer does not say whether the bucket exists; check --bucket and --endpoint"
	case e.status == http.StatusForbidden:
		e.msg += readHint
	}
	return e
}

// Without s3:ListBucket, AWS answers 403 for a missing object too.
const readHint = "; check --bucket too; reading objects must be allowed, and on AWS S3 also s3:ListBucket, which tells a missing object from a forbidden one"

// Stat compares the stored object with what we would write. The differences are
// readable phrases, which name the expected values only.
func (b *Bucket) Stat(ctx context.Context, o Object) (State, []string, error) {
	in := &s3.HeadObjectInput{Bucket: &b.name, Key: &o.Key}
	out, err := b.client.HeadObject(ctx, in)
	if !b.found && httpStatus(err) == http.StatusNotFound {
		if err := b.find(ctx, o.Key); err != nil {
			return Absent, nil, err
		}
		out, err = b.client.HeadObject(ctx, in) // it may be there by now
	}
	if err != nil {
		e := translate(ctx, fmt.Sprintf("looking up %q", o.Key), err)
		switch e.status {
		case http.StatusNotFound:
			if !b.found {
				return Absent, nil, fmt.Errorf("looking up %q failed: the service has the object for GET but not for HEAD; check --endpoint", o.Key)
			}
			return Absent, nil, nil
		case http.StatusForbidden:
			e.msg += readHint
		}
		return Absent, nil, e
	}
	b.found = true

	var diff []string
	compare := func(name, got, want string) {
		switch {
		case got == want:
		case want == "":
			diff = append(diff, "it has a "+name+", but none is expected")
		case got == "":
			diff = append(diff, fmt.Sprintf("it has no %s, expected %q", name, want))
		default:
			diff = append(diff, fmt.Sprintf("its %s is not %q", name, want))
		}
	}
	if out.ContentLength == nil {
		diff = append(diff, "its size is unknown")
	} else if *out.ContentLength != o.Size {
		diff = append(diff, fmt.Sprintf("its size is not %d bytes", o.Size))
	}
	digest, found := "", false
	for name, value := range out.Metadata {
		if strings.EqualFold(name, digestName) {
			digest, found = value, true
		}
	}
	if !found {
		diff = append(diff, "it has no "+digestName+" metadata, so its contents cannot be verified")
	} else {
		compare(digestName, digest, o.Digest)
	}
	compare("Content-Type", aws.ToString(out.ContentType), o.ContentType)
	compare("Cache-Control", aws.ToString(out.CacheControl), o.CacheControl)
	compare("Content-Encoding", aws.ToString(out.ContentEncoding), "")
	compare("Content-Disposition", aws.ToString(out.ContentDisposition), "")
	if len(diff) > 0 {
		return Different, diff, nil
	}
	return Same, nil, nil
}

// Leftovers returns warnings about unfinished uploads that this run may have
// left.
func (b *Bucket) Leftovers() []string { return slices.Clone(b.leftovers) }
