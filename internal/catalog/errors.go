package catalog

import "errors"

var (
	errNotConfigured = errors.New("catalog is not configured")
	errDepth         = errors.New("depth must be from 1 to 3")
	errName          = errors.New("name or qn is required")
)
