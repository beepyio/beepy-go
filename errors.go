// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"syscall"
)

const (
	reasonTimeout  = "timeout"
	reasonRedirect = "redirect"

	codeDetailsNotShown = "details_not_shown"
)

// APIError says that the API answered with an error.
type APIError struct {
	// Status is the HTTP status.
	Status int
	// Code is the code of the problem, or "http_" and the status when the answer holds no problem. New codes may
	// come at any time.
	Code string
	// Problem is the whole problem, or nil when the answer holds none.
	Problem *Problem
	// RequestID names the request, for a question to the support.
	RequestID *string
	// RetryAfterS is how many seconds the API asks to wait before another try.
	RetryAfterS *int
}

// Error returns the code.
func (e *APIError) Error() string { return e.Code }

// DetailsError says that an ask was made but does not show the Details that were sent, as with an API that does not
// know them yet. A yes to it would be a yes to something else, so the SDK has canceled it. Never act on its answer.
type DetailsError struct {
	// Status is the HTTP status of the answer that made the ask.
	Status int
	// Code is "details_not_shown".
	Code string
	// RequestID names the request that made the ask, for a question to the support.
	RequestID *string
	// Ask is the ask after the cancel. When it is still pending, the cancel failed and it may be open in Beepy.
	Ask Ask
}

// Error returns the code.
func (e *DetailsError) Error() string { return e.Code }

// NetworkError says that there was no HTTP answer. The request may still have reached the API.
type NetworkError struct {
	// URL is the scheme and the host of the API address.
	URL string
	// Reason is "timeout", "redirect", or a short text of the platform.
	Reason string
}

// Error names the address and the reason.
func (e *NetworkError) Error() string { return "no answer from " + e.URL + ": " + e.Reason }

// ConfigError says that an option or an argument is wrong. Nothing was sent.
type ConfigError struct {
	message string
}

// Error names the option or the argument.
func (e *ConfigError) Error() string { return e.message }

// WebhookError says that a webhook check failed.
type WebhookError struct {
	// Reason is one of "missing_header", "bad_timestamp", "timestamp_out_of_tolerance", "no_matching_signature",
	// "bad_secret" and "bad_payload".
	Reason string
}

// Error names the reason.
func (e *WebhookError) Error() string { return "the webhook check failed: " + e.Reason }

func configError(message string) error { return &ConfigError{message} }

// reasonOf puts a failed exchange in a few words. Only texts known to hold no part of a request or an answer pass:
// other errors of net/http may quote a header.
func reasonOf(err error) string {
	if t, ok := errors.AsType[net.Error](err); ok && t.Timeout() {
		return reasonTimeout
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error()
	}
	if e, ok := errors.AsType[*net.DNSError](err); ok {
		return e.Err
	}
	if e, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return e.Err.Error()
	}
	for _, end := range []error{io.EOF, io.ErrUnexpectedEOF} {
		if errors.Is(err, end) {
			return end.Error()
		}
	}
	return "connection failed"
}
