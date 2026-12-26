package vcs

import "bytes"

func (r *repo) pack(ids []string) ([]byte, error) {
	var buf bytes.Buffer
	_, err := r.writePack(&buf, ids, standardPack(), nil)
	return buf.Bytes(), err
}
func (r *repo) unpack(b []byte) error {
	_, err := r.readPack(bytes.NewReader(b))
	return err
}
