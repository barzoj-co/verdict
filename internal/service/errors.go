package service

import "errors"

var (
	// ErrInvalid indicates a bad client request.
	ErrInvalid = errors.New("invalid")
	// ErrForbidden indicates insufficient scope.
	ErrForbidden = errors.New("forbidden")
	// ErrUnauthorized indicates missing/invalid credentials (rarely returned from service).
	ErrUnauthorized = errors.New("unauthorized")
	// ErrConflict indicates a uniqueness or state conflict (409).
	ErrConflict = errors.New("conflict")
	// ErrPrecondition indicates a failed optimistic concurrency check (412).
	ErrPrecondition = errors.New("precondition failed")
	// ErrNotFound indicates a missing entity within the caller's visibility (404).
	ErrNotFound = errors.New("not found")
	// ErrPayloadTooLarge indicates an ingest payload above the configured limit (413).
	ErrPayloadTooLarge = errors.New("payload too large")
)
