//go:build !unix

package main

// Without a persistent file identity, require an empty output folder.
func databaseIdentity(string) (string, error) { return "", nil }
