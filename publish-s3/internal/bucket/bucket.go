// Package bucket publishes verified files to an S3 bucket. It never replaces or
// deletes an object, and its errors never repeat what the SDK or the service
// said, because those texts may hold secrets.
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

// Bucket is a bucket that Open has found.
type Bucket struct {
	client    *s3.Client
	name      string
	checkKey  string
	leftovers []string
}

// Open loads the SDK's standard configuration and checks that the bucket is
// there.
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
	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &b.name}); err != nil {
		e := translate(ctx, fmt.Sprintf("checking bucket %q", b.name), err)
		switch e.status {
		case http.StatusNotFound:
			e.msg += "; check --bucket and --endpoint, this tool does not create buckets"
		case http.StatusForbidden:
			e.msg += "; the s3:ListBucket permission is needed"
		}
		return nil, e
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

// Stat compares the stored object with what we would write. The differences are
// readable phrases.
func (b *Bucket) Stat(ctx context.Context, o Object) (State, []string, error) {
	out, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &b.name, Key: &o.Key})
	if err != nil {
		e := translate(ctx, fmt.Sprintf("looking up %q", o.Key), err)
		switch e.status {
		case http.StatusNotFound:
			return Absent, nil, nil
		case http.StatusForbidden:
			// Without this permission a missing object is "forbidden" too.
			e.msg += "; the s3:ListBucket permission is needed to tell a missing object from a forbidden one"
		}
		return Absent, nil, e
	}

	var diff []string
	compare := func(name, got, want string) {
		if got != want {
			diff = append(diff, fmt.Sprintf("%s is %q instead of %q", name, got, want))
		}
	}
	if out.ContentLength == nil {
		diff = append(diff, "its size is unknown")
	} else if *out.ContentLength != o.Size {
		diff = append(diff, fmt.Sprintf("its size is %d bytes instead of %d", *out.ContentLength, o.Size))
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
