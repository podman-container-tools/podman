package define

import (
	"errors"
)

var (
	// ErrNoSuchSecret indicates that the secret does not exist.
	ErrNoSuchSecret = errors.New("no such secret")

	// ErrSecretIDExists indicates that there is secret data already associated with an id.
	ErrSecretIDExists = errors.New("secret data with ID already exists")

	// ErrInvalidKey indicates that something about your key is wrong.
	ErrInvalidKey = errors.New("invalid key")

	// ErrInvalidArg indicates that an invalid argument was passed.
	ErrInvalidArg = errors.New("invalid argument")

	// ErrSecretExists indicates that a secret with the given name already exists.
	ErrSecretExists = errors.New("secret already exists")
)
