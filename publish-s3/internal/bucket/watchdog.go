package bucket

import (
	"context"
	"io"
	"net/http"
	"time"
)

// stallTimeout ends a request that makes no progress. It does not limit the
// whole request, because a slow connection may need long for one part.
var stallTimeout = 2 * time.Minute

// stalled is a timeout for the SDK, which then tries again.
type stalled struct{}

func (stalled) Error() string   { return "no progress" }
func (stalled) Timeout() bool   { return true }
func (stalled) Temporary() bool { return true }

// watchdog cancels a request if nothing is sent or received for too long. The
// timeouts of http.Transport do not cover a peer that stops reading.
type watchdog struct{ next http.RoundTripper }

func (w watchdog) RoundTrip(in *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(in.Context())
	timer := time.AfterFunc(stallTimeout, func() { cancel(stalled{}) })
	watch := func(body io.ReadCloser) io.ReadCloser {
		return &watchedBody{ReadCloser: body, ctx: ctx, timer: timer}
	}
	request := in.WithContext(ctx)
	if in.Body != nil && in.Body != http.NoBody {
		request.Body = watch(in.Body)
		request.GetBody = nil // the SDK repeats requests itself
	}
	response, err := w.next.RoundTrip(request)
	if err != nil {
		timer.Stop()
		err = cause(ctx, err)
		cancel(nil)
		return nil, err
	}
	timer.Reset(stallTimeout)
	body := watch(response.Body).(*watchedBody)
	body.done = func() {
		timer.Stop()
		cancel(nil)
	}
	response.Body = body
	return response, nil
}

// cause returns the timeout instead of the cancellation that it has caused.
func cause(ctx context.Context, err error) error {
	if c, ok := context.Cause(ctx).(stalled); ok {
		return c
	}
	return err
}

type watchedBody struct {
	io.ReadCloser
	ctx   context.Context
	timer *time.Timer
	done  func()
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(stallTimeout)
	}
	if err != nil && err != io.EOF {
		err = cause(b.ctx, err)
	}
	return n, err
}

func (b *watchedBody) Close() error {
	if b.done != nil {
		defer b.done()
	}
	return b.ReadCloser.Close()
}
