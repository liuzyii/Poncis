package biz

// Code describes a business failure without choosing an HTTP status or database type.
type Code string

const (
	CodeInvalid      Code = "invalid_request"
	CodeNotFound     Code = "not_found"
	CodeConflict     Code = "conflict"
	CodeForbidden    Code = "forbidden"
	CodeUnauthorized Code = "unauthorized"
	CodeUnavailable  Code = "unavailable"
)

// Public reasons identify expected refusals independently of their explanatory text.
const (
	ReasonNoSavedOriginalText         = "no_saved_original_text"
	ReasonProjectPageLimitExceeded    = "project_page_limit_exceeded"
	ReasonExportMarkerRequired        = "export_marker_required"
	ReasonExportOriginalUnavailable   = "export_original_unavailable"
	ReasonCurrentPasswordIncorrect    = "current_password_incorrect"
	ReasonTermExtractionNotConfigured = "term_extraction_not_configured"
	ReasonTermExtractionTimedOut      = "term_extraction_timed_out"
	ReasonTermExtractionFailed        = "term_extraction_failed"
	ReasonTermExtractionInvalidResult = "term_extraction_invalid_result"
)

// Error carries a safe business message and an optional underlying cause for diagnostics.
type Error struct {
	Code    Code
	Message string
	// Reason preserves a domain-specific public protocol code without choosing an HTTP status.
	Reason string
	Cause  error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Cause }
