package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func (r *repo) advertiseV2() []byte {
	fetch := "fetch=shallow filter wait-for-done ref-in-want"
	if r.setting("uploadpack", "blobpackfileuri") != "" {
		fetch += " packfile-uris"
	}
	caps := []string{"version 2", "agent=Revfloe/" + version, "ls-refs=unborn", fetch, "object-info", "object-format=" + r.hashName()}
	if r.boolean("uploadpack", "advertisebundleuris", false) || r.setting("bundle", "version") == "1" {
		caps = append(caps, "bundle-uri")
	}
	var b strings.Builder
	for _, c := range caps {
		b.WriteString(packet(c + "\n"))
	}
	b.WriteString("0000")
	return []byte(b.String())
}
func (r *repo) objectInfo(args []string, w io.Writer) error {
	var attrs, ids []string
	for _, line := range args {
		switch line {
		case "size", "type":
			if len(ids) > 0 || len(attrs) > 1 || len(attrs) > 0 && attrs[0] == line {
				return errProtocol
			}
			attrs = append(attrs, line)
		default:
			id, ok := strings.CutPrefix(line, "oid ")
			if !ok || !r.validID(id) || len(attrs) == 0 {
				return errProtocol
			}
			ids = append(ids, id)
		}
	}
	if len(attrs) == 0 || len(ids) == 0 {
		return errProtocol
	}
	refs, _, e := r.publicRefs(true)
	if e != nil {
		return e
	}
	tips := map[string]bool{}
	for _, id := range refs {
		tips[id] = true
	}
	known := map[string]bool{}
	// Only disclose metadata for objects reachable from advertised refs.
	reachable, e := r.walkObjects(keys(tips), nil, nil, false)
	if e != nil {
		return e
	}
	for _, id := range reachable {
		known[id] = true
	}
	for _, key := range attrs {
		if _, e = io.WriteString(w, packet(key+"\n")); e != nil {
			return e
		}
	}
	for _, id := range ids {
		line := id + " "
		if known[id] {
			obj, e := r.readLocal(id)
			if e != nil {
				return e
			}
			var vals []string
			for _, key := range attrs {
				if key == "size" {
					vals = append(vals, fmt.Sprint(len(obj.data)))
				} else {
					vals = append(vals, obj.kind)
				}
			}
			line += strings.Join(vals, " ")
		}
		if _, e = io.WriteString(w, packet(line+"\n")); e != nil {
			return e
		}
	}
	_, e = io.WriteString(w, "0000")
	return e
}
func (r *repo) bundleURIs(w io.Writer) error {
	for _, v := range r.configItems() {
		if !strings.HasPrefix(v.key, "bundle.") || unsafeText(v.key+v.value) {
			continue
		}
		if v.key != "bundle.version" && v.key != "bundle.mode" && v.key != "bundle.heuristic" && !strings.HasSuffix(v.key, ".uri") && !strings.HasSuffix(v.key, ".creationtoken") {
			continue
		}
		if len(v.key)+len(v.value) > maxPacket-6 {
			return errProtocol
		}
		if _, e := io.WriteString(w, packet(v.key+"="+v.value+"\n")); e != nil {
			return e
		}
	}
	_, e := io.WriteString(w, "0000")
	return e
}

// URI hints come from an untrusted peer. Never send credentials, follow a
// redirect, read a local file or switch origin on its instruction.
func (s *wireSession) peerURI(raw string) (string, error) {
	if s == nil || s.http == nil || raw == "" || unsafeText(raw) {
		return "", errProtocol
	}
	base, e := url.Parse(s.http.location + "/")
	if e != nil {
		return "", errProtocol
	}
	v, e := base.Parse(raw)
	if e != nil || v.User != nil || v.Fragment != "" || v.Host != base.Host || v.Scheme != base.Scheme || v.Opaque != "" {
		return "", errProtocol
	}
	return v.String(), nil
}
func fetchURI(raw string, load func(string) error) error {
	if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		return errors.New("unsupported transfer URI")
	}
	req, e := http.NewRequest(http.MethodGet, raw, nil)
	if e != nil || req.URL.User != nil || req.URL.Host == "" {
		return errProtocol
	}
	client := http.Client{Timeout: transferTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 2; i++ {
		resp, e := client.Do(req)
		if e != nil {
			if i == 0 {
				continue
			}
			return errors.New("URI download failed")
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("URI returned HTTP %d", resp.StatusCode)
		}
		f, e := os.CreateTemp("", "revfloe-transfer-*")
		if e != nil {
			resp.Body.Close()
			return e
		}
		defer os.Remove(f.Name())
		n, err := io.Copy(f, io.LimitReader(resp.Body, maxPackBytes+maxControlBytes+1))
		resp.Body.Close()
		if e = f.Close(); e != nil {
			return e
		}
		if n > maxPackBytes+maxControlBytes {
			return errProtocol
		}
		if err != nil {
			if i == 0 && errors.Is(err, io.ErrUnexpectedEOF) {
				continue
			}
			return err
		}
		return load(f.Name())
	}
	return errProtocol
}
func (r *repo) seedBundle(raw string) error {
	read := func(file string) error {
		a, e := r.loadBundle(file, "unbundle", io.Discard)
		if e != nil {
			return e
		}
		return r.mutate("bundle-uri", func() error {
			for _, ref := range keys(a.refs) {
				branch, ok := strings.CutPrefix(ref, headsPrefix)
				if !ok {
					continue
				}
				dest := "refs/bundles/" + branch
				old, e := r.ref(dest)
				if e != nil {
					return e
				}
				if old != "" {
					ff, e := r.fastForward(old, a.refs[ref])
					if e != nil {
						return e
					}
					if !ff {
						continue
					}
				}
				if e = r.update(dest, old, a.refs[ref], "bundle-uri"); e != nil {
					return e
				}
			}
			return nil
		})
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return fetchURI(raw, read)
	}
	loc, e := remoteEndpoint(raw)
	if e != nil || loc.scheme != "" {
		return errors.New("invalid bundle location")
	}
	return read(loc.location)
}
func (s *wireSession) discoverBundles(r *repo) error {
	entries := map[string]string{}
	e := s.exchange(s.command("bundle-uri", nil), func(src io.Reader) error {
		return readLines(src, func(v string) error {
			k, value, ok := strings.Cut(v, "=")
			if !ok || !strings.HasPrefix(k, "bundle.") || len(entries) >= 1024 {
				return errProtocol
			}
			entries[k] = value
			return nil
		})
	}, false)
	if e != nil {
		return e
	}
	if entries["bundle.version"] != "1" {
		return nil
	}
	count := 0
	for _, k := range keys(entries) {
		if !strings.HasSuffix(k, ".uri") {
			continue
		}
		v, e := s.peerURI(entries[k])
		if e != nil {
			continue
		}
		count++
		if count > 32 {
			break
		}
		if e = r.seedBundle(v); e == nil && entries["bundle.mode"] == "any" {
			break
		}
	}
	return nil
}
func (r *repo) sendPackURIs(ids []string, schemes string, w io.Writer) ([]string, error) {
	if schemes == "" {
		return ids, nil
	}
	routes := map[string]string{}
	for _, v := range r.configItems() {
		if v.key != "uploadpack.blobpackfileuri" {
			continue
		}
		f := strings.Fields(v.value)
		if len(f) != 3 || !r.validID(f[0]) || !r.validID(f[1]) || unsafeText(v.value) || len(v.value) > maxPacket-5 {
			return nil, errors.New("invalid blobPackfileUri")
		}
		uri, e := url.Parse(f[2])
		if e != nil || uri.User != nil || uri.Scheme != "http" && uri.Scheme != "https" {
			return nil, errors.New("invalid pack URI")
		}
		if strings.Contains(","+schemes+",", ","+uri.Scheme+",") {
			routes[f[0]] = f[1] + " " + f[2]
		}
	}
	external := map[string]bool{}
	keep := ids[:0]
	for _, id := range ids {
		if line := routes[id]; line != "" {
			external[line] = true
		} else {
			keep = append(keep, id)
		}
	}
	if len(external) > 0 {
		if _, e := io.WriteString(w, packet("packfile-uris\n")); e != nil {
			return nil, e
		}
		for _, line := range keys(external) {
			if _, e := io.WriteString(w, packet(line+"\n")); e != nil {
				return nil, e
			}
		}
		if _, e := io.WriteString(w, "0001"); e != nil {
			return nil, e
		}
	}
	return keep, nil
}
func (s *wireSession) receivePackURI(r *repo, row string) error {
	digest, raw, ok := strings.Cut(row, " ")
	if !ok || !r.validID(digest) {
		return errProtocol
	}
	uri, e := s.peerURI(raw)
	if e != nil {
		return e
	}
	return fetchURI(uri, func(p string) error {
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		defer f.Close()
		trailer := make([]byte, r.hashSize())
		if _, e = f.Seek(-int64(len(trailer)), io.SeekEnd); e != nil {
			return e
		}
		if _, e = io.ReadFull(f, trailer); e != nil || fmt.Sprintf("%x", trailer) != digest {
			return errors.New("unexpected URI pack digest")
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			return e
		}
		name, e := r.readPack(f)
		if e != nil {
			return e
		}
		if name != "pack-"+digest {
			return errors.New("unexpected URI pack contents")
		}
		return nil
	})
}
func readSection(rd io.Reader, fn func(string) error) error {
	lim := &io.LimitedReader{R: rd, N: maxControlBytes}
	for {
		kind, b, e := frame(lim)
		if e != nil {
			return e
		}
		if kind == delimiterPacket {
			return nil
		}
		b = bytes.TrimSuffix(b, []byte("\n"))
		if kind != dataPacket || len(b) == 0 || bytes.ContainsAny(b, "\r\n\x00") {
			return errProtocol
		}
		if e = fn(string(b)); e != nil {
			return e
		}
	}
}

// Bound negotiation work even when a repository has millions of refs.
// Include nearby ancestors when local tips have diverged from the server.
func (r *repo) negotiationHaves(refs map[string]string) map[string]bool {
	have := map[string]bool{}
	for _, name := range keys(refs) {
		if strings.HasPrefix(name, headsPrefix) || strings.HasPrefix(name, remotesPrefix) || strings.HasPrefix(name, "refs/bundles/") {
			have[refs[name]] = true
		}
		if len(have) >= 4096 {
			break
		}
	}
	if len(have) > 64 || len(r.shallow) != 0 || r.promisor != "" {
		return have
	}
	seen := map[string]bool{}
	for _, id := range keys(have) {
		for depth := 1; depth <= 64 && len(seen) < 512 && !seen[id]; depth++ {
			seen[id] = true
			obj, e := r.readLocal(id)
			if e != nil {
				break
			}
			c, e := decodeCommit(obj)
			if e != nil || len(c.parents) == 0 {
				break
			}
			id = c.parents[0]
			if depth <= 4 || depth&(depth-1) == 0 {
				have[id] = true
			}
		}
	}
	return have
}
