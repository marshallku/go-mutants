//go:build homebound

package store

// marker is the name of the files the tests write. It exists only with the build tag that the GOFLAGS of the
// test's GOENV file set, so the tests build only where that file applies.
const marker = "go-mutants-homebound-marker"
