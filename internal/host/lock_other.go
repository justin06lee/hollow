//go:build !unix

package host

// Lock does nothing where there is no flock: no backend runs there either.
func Lock(dir string) (release func(), err error) { return func() {}, nil }
