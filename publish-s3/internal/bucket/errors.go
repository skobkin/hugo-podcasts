package bucket

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// opError is a failed request in our own words. Of the original error it keeps
// only the HTTP status, a known error code and whether it was cancelled.
type opError struct {
	msg    string
	status int
	code   string
	cause  error
}

func (e *opError) Error() string { return e.msg }

func (e *opError) Unwrap() error { return e.cause }

// hints lists the error codes that are safe to show.
var hints = map[string]string{
	"AccessDenied":                 "check the permissions of the credentials",
	"AllAccessDisabled":            "access to the bucket is disabled",
	"AuthorizationHeaderMalformed": "wrong region or endpoint; check --region and --endpoint",
	"BadDigest":                    "the data was damaged on the way; run the command again",
	"ConditionalRequestConflict":   "another write of the same key was in progress; run the command again",
	"EntityTooLarge":               "the service has a lower size limit; use a smaller --part-size",
	"EntityTooSmall":               "the service needs larger parts; use a larger --part-size",
	"ExpiredToken":                 "the temporary credentials have expired; get new ones",
	"InternalError":                "the service failed; run the command again later",
	"InvalidAccessKeyId":           "the access key is unknown to this service; check the credentials and --endpoint",
	"InvalidArgument":              "the service does not accept the request",
	"InvalidBucketName":            "check --bucket",
	"InvalidToken":                 "the session token is not valid; get new credentials",
	"KeyTooLongError":              "the key is too long for the service; use a shorter file name",
	"NoSuchBucket":                 "check --bucket and --endpoint",
	"NoSuchUpload":                 "the upload is gone; run the command again",
	"NotImplemented":               "the service does not support this operation, so it cannot be used",
	"PermanentRedirect":            "wrong region or endpoint; check --region and --endpoint",
	"PreconditionFailed":           "the object exists already",
	"RequestTimeTooSkewed":         "correct the clock of this machine",
	"RequestTimeout":               "the connection is too slow or broke; run the command again",
	"ServiceUnavailable":           "the service is busy; run the command again later",
	"SignatureDoesNotMatch":        "check the secret access key, --region and --endpoint",
	"SlowDown":                     "the service asks to slow down; run the command again later",
	"Unauthorized":                 "check the credentials and --endpoint",
	"XAmzContentSHA256Mismatch":    "the data was damaged on the way; run the command again",
}

var statusHints = map[int]string{
	301: "wrong region or endpoint; check --region and --endpoint",
	307: "wrong region or endpoint; check --region and --endpoint",
	308: "wrong region or endpoint; check --region and --endpoint",
	400: "check --region, --endpoint and the credentials",
	401: "check the credentials and --endpoint",
	403: "access denied; check the credentials and their permissions",
	404: "not found",
	409: "another write was in progress",
	412: "the object exists already",
	429: "too many requests; run the command again later",
	501: "the service does not support this operation",
}

func httpStatus(err error) int {
	if e, ok := errors.AsType[*opError](err); ok {
		return e.status
	}
	var r interface{ HTTPStatusCode() int }
	if errors.As(err, &r) {
		return r.HTTPStatusCode()
	}
	return 0
}

func cancelled(ctx context.Context, err error) error {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(ctx.Err(), cause) || errors.Is(err, cause) {
			return cause
		}
	}
	return nil
}

func translate(ctx context.Context, what string, err error) *opError {
	e := &opError{status: httpStatus(err), cause: cancelled(ctx, err)}
	if api, ok := errors.AsType[smithy.APIError](err); ok {
		if _, known := hints[api.ErrorCode()]; known {
			e.code = api.ErrorCode()
		}
	}
	var reason string
	switch {
	case e.cause == context.Canceled:
		reason = "cancelled"
	case e.cause != nil:
		reason = "timed out"
	case e.code != "":
		reason = fmt.Sprintf("%s (HTTP %d): %s", e.code, e.status, hints[e.code])
	case e.status != 0:
		reason = fmt.Sprintf("HTTP %d", e.status)
		if hint := statusHints[e.status]; hint != "" {
			reason += ": " + hint
		}
	default:
		reason = networkReason(err)
	}
	e.msg = what + " failed: " + reason
	return e
}

// networkReason names only the class of a failure without a response.
func networkReason(err error) string {
	if _, ok := errors.AsType[*smithyhttp.RequestSendError](err); !ok {
		return "the request could not be prepared or signed; check the credentials and settings"
	}
	var netErr net.Error
	switch {
	case isA[*net.DNSError](err):
		return "the host name of the endpoint cannot be resolved; check --endpoint and --region"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the connection was refused; check --endpoint"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "the network timed out; run the command again"
	case isA[*tls.CertificateVerificationError](err), isA[x509.UnknownAuthorityError](err),
		isA[x509.HostnameError](err), isA[tls.RecordHeaderError](err), isA[tls.AlertError](err):
		return "the TLS connection failed; check the certificate of the endpoint"
	}
	return "the connection failed; run the command again"
}

func isA[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}

// configError does not repeat the SDK, whose messages can quote the files.
func configError(ctx context.Context, err error) error {
	if cause := cancelled(ctx, err); cause != nil {
		return fmt.Errorf("loading the AWS configuration was cancelled: %w", cause)
	}
	switch {
	case isA[config.SharedConfigProfileNotExistError](err):
		return errors.New("the AWS profile does not exist; check AWS_PROFILE and the AWS config files")
	case isA[config.SharedConfigLoadError](err):
		return errors.New("an AWS config or credentials file cannot be read; check its syntax and permissions")
	}
	return errors.New("the AWS configuration is not valid; check the AWS_ environment variables, the profile and the files they name")
}

// credentialsError looks only at our own limit in ctx. The SDK has shorter ones,
// for example for a metadata service that does not exist on this machine.
func credentialsError(ctx context.Context) error {
	switch cause := cancelled(ctx, nil); cause {
	case nil:
	case context.DeadlineExceeded:
		return fmt.Errorf("getting the AWS credentials took too long: %w", cause)
	default:
		return fmt.Errorf("getting the AWS credentials was cancelled: %w", cause)
	}
	return errors.New("no usable AWS credentials; set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY (with AWS_SESSION_TOKEN for temporary ones), or AWS_PROFILE")
}
