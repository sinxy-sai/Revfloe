package vcs

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"strings"
)

// The algorithm belongs to the repository, including when the same process
// serves multiple repositories or copies objects between local endpoints.
func (r *repo) hashSize() int {
	if r != nil && r.sha256 {
		return sha256.Size
	}
	return sha1.Size
}
func (r *repo) hashName() string {
	if r.hashSize() == 32 {
		return "sha256"
	}
	return "sha1"
}
func hashVersion(size int) byte {
	if size == 32 {
		return 2
	}
	return 1
}
func hashFor(size int) hash.Hash {
	if size == 32 {
		return sha256.New()
	}
	return sha1.New()
}
func checksum(size int, b []byte) []byte { h := hashFor(size); h.Write(b); return h.Sum(nil) }
func (r *repo) validID(id string) bool   { return len(id) == 2*r.hashSize() && validOID(id) }
func (r *repo) zero() string             { return strings.Repeat("0", 2*r.hashSize()) }
func isZero(id string) bool              { return id == zeroID || len(id) == 64 && strings.Trim(id, "0") == "" }
func (r *repo) logOID(id string) string {
	if id == "" {
		return r.zero()
	}
	return id
}
func (o object) oid(n int) string {
	h := hashFor(n)
	h.Write(o.header())
	h.Write(o.data)
	return hex.EncodeToString(h.Sum(nil))
}
func (r *repo) oid(o object) string { return o.oid(r.hashSize()) }
func (r *repo) refFormat() string {
	if r.tables {
		return "reftable"
	}
	return "files"
}
func initFormat(path, branch string, bare, native bool, algorithm, storage string) (*repo, error) {
	if algorithm != "sha1" && algorithm != "sha256" {
		return nil, errors.New("unsupported object format")
	}
	if storage != "files" && storage != "reftable" {
		return nil, errors.New("unsupported ref format")
	}
	return createRepo(path, branch, bare, native, algorithm == "sha256", storage == "reftable")
}
