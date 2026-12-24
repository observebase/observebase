package a2a

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/egress"
)

const maxBodyBytes = 4 << 20

type statusError struct{ status int }

func (e *statusError) Error() string { return "agent answered status " + strconv.Itoa(e.status) }

type bounded struct{ next http.RoundTripper }

func (b bounded) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := b.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		_ = resp.Body.Close()
		return nil, &statusError{status: resp.StatusCode}
	}
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "text/event-stream" {
		resp.Body = &cappedBody{ReadCloser: resp.Body, left: maxBodyBytes}
	}
	return resp, nil
}

type cappedBody struct {
	io.ReadCloser
	left int64
}

func (c *cappedBody) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var probe [1]byte
		if n, err := c.ReadCloser.Read(probe[:]); n > 0 {
			return 0, ErrTooLarge
		} else if err != nil {
			return 0, err
		}
		return 0, nil
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.ReadCloser.Read(p)
	c.left -= int64(n)
	return n, err
}

func contextError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	return nil
}

func egressCause(err error) error {
	var hostErr *egress.HostError
	if errors.As(err, &hostErr) {
		return hostErr
	}
	for _, sentinel := range []error{egress.ErrBlockedAddress, egress.ErrNotAllowed, egress.ErrInvalidURL} {
		if errors.Is(err, sentinel) {
			return sentinel
		}
	}
	return nil
}

func unreachable(err error) error {
	if cause := egressCause(err); cause != nil {
		return errors.Join(ErrUnreachable, ErrNotSent, cause)
	}
	var status *statusError
	if errors.As(err, &status) {
		return errors.Join(ErrUnreachable, status)
	}
	var op *net.OpError
	if errors.As(err, &op) {
		if op.Op == "dial" {
			return errors.Join(ErrUnreachable, ErrNotSent, op)
		}
		return errors.Join(ErrUnreachable, op)
	}
	if failedHandshake(err) {
		return errors.Join(ErrUnreachable, ErrNotSent)
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrUnreachable
	}
	return nil
}

func failedHandshake(err error) bool {
	var verification *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	return errors.As(err, &verification) || errors.As(err, &record)
}

var wireErrors = []struct{ from, to error }{
	{wire.ErrUnauthenticated, ErrUnauthenticated},
	{wire.ErrUnauthorized, ErrUnauthenticated},
	{wire.ErrTaskNotFound, ErrTaskNotFound},
	{wire.ErrTaskNotCancelable, ErrNotCancelable},
	{wire.ErrPushNotificationNotSupported, ErrPushNotSupported},
	{wire.ErrUnsupportedOperation, ErrUnsupported},
	{wire.ErrMethodNotFound, ErrUnsupported},
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := contextError(err); ctxErr != nil {
		return ctxErr
	}
	for _, ours := range []error{ErrUnauthenticated, ErrTooLarge} {
		if errors.Is(err, ours) {
			return ours
		}
	}
	if errors.Is(err, ErrUnreachable) {
		return err
	}
	if failure := unreachable(err); failure != nil {
		return failure
	}
	for _, m := range wireErrors {
		if errors.Is(err, m.from) {
			return m.to
		}
	}
	return ErrFailed
}
