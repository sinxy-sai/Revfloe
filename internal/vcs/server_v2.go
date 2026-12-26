package vcs

import (
	"bytes"
	"io"
	"strings"
)

func serverVersion(header, service string) int {
	for _, v := range strings.Split(header, ":") {
		if v == "version=2" && service == uploadService {
			return 2
		}
		if v == "version=1" {
			return 1
		}
	}
	return 0
}

func (r *repo) serveV2(data []byte, dst io.Writer) error {
	src := bytes.NewReader(data)
	return r.commandV2(src, dst)
}

func (r *repo) commandV2(src io.Reader, dst io.Writer) error {
	command := ""
	noArgs := false
	for {
		kind, p, err := frame(src)
		if err != nil {
			return err
		}
		if kind == flushPacket && command == "bundle-uri" {
			noArgs = true
			break
		}
		if kind == delimiterPacket {
			break
		}
		if kind != dataPacket {
			return errProtocol
		}
		key, value, _ := strings.Cut(strings.TrimSuffix(string(p), "\n"), "=")
		switch key {
		case "command":
			if command != "" || value == "" {
				return errProtocol
			}
			command = value
		case "object-format":
			if value != r.hashName() {
				return errProtocol
			}
		case "agent":
		default:
			return errProtocol
		}
	}
	var args []string
	var err error
	if !noArgs {
		err = readLines(src, func(arg string) error { args = append(args, arg); return nil })
	}
	if err != nil {
		return errProtocol
	}
	if body, ok := src.(*bytes.Reader); ok && body.Len() != 0 {
		return errProtocol
	}
	switch command {
	case "object-info":
		return r.objectInfo(args, dst)
	case "bundle-uri":
		if len(args) != 0 || !r.boolean("uploadpack", "advertisebundleuris", false) && r.setting("bundle", "version") != "1" {
			return errProtocol
		}
		return r.bundleURIs(dst)
	case "ls-refs":
		return r.listV2(args, dst)
	case "fetch":
		return r.fetchV2(args, dst)
	}
	return errProtocol
}

func (r *repo) listV2(args []string, dst io.Writer) error {
	var prefixes []string
	var symrefs, peel, unborn bool
	for _, a := range args {
		switch a {
		case "symrefs":
			symrefs = true
		case "peel":
			peel = true
		case "unborn":
			unborn = true
		default:
			p, ok := strings.CutPrefix(a, "ref-prefix ")
			if !ok {
				return errProtocol
			}
			// Prefixes are an optional optimization. Avoid quadratic matching
			// when a client requests a large set.
			if len(prefixes) < 65 {
				prefixes = append(prefixes, p)
			}
		}
	}
	match := func(name string) bool {
		if len(prefixes) == 0 || len(prefixes) > 64 {
			return true
		}
		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		}
		return false
	}
	refs, head, err := r.publicRefs(true)
	if err != nil {
		return err
	}
	if unborn && refs["HEAD"] == "" && head != "HEAD" && !r.hiddenRef(head, "uploadpack") && !r.hiddenRef("HEAD", "uploadpack") {
		refs["HEAD"] = "unborn"
	}
	for _, name := range keys(refs) {
		if !match(name) {
			continue
		}
		line := refs[name] + " " + name
		if symrefs && name == "HEAD" && head != "HEAD" {
			line += " symref-target:" + head
		}
		if peel && strings.HasPrefix(name, "refs/tags/") {
			id, err := r.peeledTag(refs[name])
			if err != nil {
				return err
			}
			if id != "" {
				line += " peeled:" + id
			}
		}
		if len(line) > maxPacket-5 {
			return errProtocol
		}
		if _, err = io.WriteString(dst, packet(line+"\n")); err != nil {
			return err
		}
	}
	_, err = io.WriteString(dst, "0000")
	return err
}

func (r *repo) fetchV2(args []string, dst io.Writer) error {
	refs, _, err := r.publicRefs(true)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, id := range refs {
		allowed[id] = true
	}
	var wants []string
	have := map[string]bool{}
	opt := standardPack()
	opt.ofs = false
	var done, tags, wait bool
	wanted := map[string]string{}
	schemes := ""
	var depth depthNegotiation
	for _, a := range args {
		if found, err := depth.option(a); found {
			if err != nil {
				return err
			}
			continue
		}
		switch a {
		case "wait-for-done":
			wait = true
		case "done":
			done = true
		case "thin-pack", "no-progress": // full pack is always allowed
		case "ofs-delta":
			opt.ofs = true
		case "include-tag":
			tags = true
		default:
			cmd, id, ok := strings.Cut(a, " ")
			if ok && cmd == "want-ref" {
				if refs[id] == "" || wanted[id] != "" {
					return errProtocol
				}
				wanted[id] = refs[id]
				wants = append(wants, refs[id])
				continue
			}
			if ok && cmd == "packfile-uris" {
				if schemes != "" || id == "" {
					return errProtocol
				}
				schemes = id
				continue
			}
			if !ok || !r.validID(id) {
				return errProtocol
			}
			switch cmd {
			case "want":
				if !r.allowWant(id, allowed) {
					return errProtocol
				}
				wants = append(wants, id)
			case "have":
				if _, err := r.getCommit(id); err == nil {
					have[id] = true
				}
			default:
				return errProtocol
			}
		}
	}
	if len(wants) == 0 {
		return errProtocol
	}
	if !done {
		var reply strings.Builder
		reply.WriteString(packet("acknowledgments\n"))
		if len(have) == 0 {
			_, err = io.WriteString(dst, reply.String()+packet("NAK\n")+"0000")
			return err
		}
		for _, id := range keys(have) {
			reply.WriteString(packet("ACK " + id + "\n"))
		}
		if wait {
			_, err = io.WriteString(dst, reply.String()+"0000")
			return err
		}
		if _, err = io.WriteString(dst, reply.String()+packet("ready\n")+"0001"); err != nil {
			return err
		}
	}
	if err := depth.negotiate(r, wants, dst, true); err != nil {
		return err
	}
	ids, err := depth.objects(r, wants, have)
	if err != nil {
		return err
	}
	if tags {
		ids, err = r.includeTags(refs, ids)
		if err != nil {
			return err
		}
	}
	if len(wanted) > 0 {
		var reply strings.Builder
		reply.WriteString(packet("wanted-refs\n"))
		for _, ref := range keys(wanted) {
			reply.WriteString(packet(wanted[ref] + " " + ref + "\n"))
		}
		reply.WriteString("0001")
		if _, err = io.WriteString(dst, reply.String()); err != nil {
			return err
		}
	}
	if ids, err = r.sendPackURIs(ids, schemes, dst); err != nil {
		return err
	}
	if _, err = io.WriteString(dst, packet("packfile\n")); err != nil {
		return err
	}
	return r.writeBanded(dst, ids, opt)
}

func (r *repo) includeTags(refs map[string]string, ids []string) ([]string, error) {
	// Include annotated tag chains pointing at objects in this response.
	sent := map[string]bool{}
	for _, id := range ids {
		sent[id] = true
	}
	for _, name := range keys(refs) {
		if !strings.HasPrefix(name, "refs/tags/") || sent[refs[name]] {
			continue
		}
		peeled, err := r.peeledTag(refs[name])
		if err != nil {
			return nil, err
		}
		if sent[peeled] {
			for id := refs[name]; !sent[id]; {
				o, err := r.read(id)
				if err != nil {
					return nil, err
				}
				ids = append(ids, id)
				sent[id] = true
				id = field(o.data, "object")
			}
		}
	}
	return ids, nil
}

func (r *repo) writeBanded(dst io.Writer, ids []string, opt packOptions) error {
	if _, err := r.writePack(bandWriter{dst}, ids, opt, nil); err != nil {
		return err
	}
	_, err := io.WriteString(dst, "0000")
	return err
}
