package imagebuilder

// BuildError is a failed build of the tool image.
// When it wraps the exit error of podman, podman already printed the output.
type BuildError struct{ Err error }

// Error returns the text of Err.
func (e BuildError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e BuildError) Unwrap() error { return e.Err }

// UpdateCheckError is a failed check for the latest version of a tool image that exists.
// The tool image stays usable.
type UpdateCheckError struct{ Err error }

// Error returns the text of Err.
func (e UpdateCheckError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e UpdateCheckError) Unwrap() error { return e.Err }

// UpdateError is a failed update of a tool image that exists.
// The tool image stays usable.
type UpdateError struct{ Err error }

// Error returns the text of Err.
func (e UpdateError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e UpdateError) Unwrap() error { return e.Err }
