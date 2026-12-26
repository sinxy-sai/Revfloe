package vcs

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
)

// These commands serve a single authorized repository on inherited pipes.
// They never listen on a socket, interpret SSH_ORIGINAL_COMMAND or perform
// authentication. The caller (e.g. sshd) must authorize the command/path.
func packService(name, dir string, opts options, in io.Reader, out io.Writer) error {
	r, err := openRepo(dir, false)
	if err != nil {
		return err
	}
	if !r.bare {
		return errors.New("pack service requires a bare repository")
	}
	service := "git-" + name
	if service != uploadService && service != receiveService {
		return errProtocol
	}
	ver := serverVersion(os.Getenv("GIT_PROTOCOL"), service)
	stateless := opts.has("--stateless-rpc")
	if opts.has("--advertise-refs") || !stateless {
		ad, err := r.advertisement(service, ver)
		if err != nil {
			return err
		}
		if _, err = out.Write(ad); err != nil || opts.has("--advertise-refs") {
			return err
		}
	}
	src := bufio.NewReader(in)
	if service == receiveService {
		if !stateless {
			if b, err := src.Peek(4); err == nil && string(b) == "0000" {
				return nil
			}
		}
		reply, err := r.receiveRequest(src, stateless)
		if err != nil {
			return err
		}
		_, err = out.Write(reply)
		return err
	}
	if ver != 2 {
		return r.uploadRequest(src, out, !stateless)
	}
	if stateless {
		data, err := readControl(src)
		if err != nil {
			return err
		}
		return r.serveV2(data, out)
	}
	// In protocol v2 the same SSH session can issue multiple commands.
	for {
		prefix, err := src.Peek(4)
		if err == io.EOF && len(prefix) == 0 || string(prefix) == "0000" {
			return nil
		}
		if err != nil {
			return err
		}
		if err = r.commandV2(io.LimitReader(src, maxControlBytes), out); err != nil {
			return err
		}
	}
}

func (r *repo) uploadRequest(src io.Reader, dst io.Writer, stateful bool) error {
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
	var reply strings.Builder
	var common string
	var depth depthNegotiation
	haveBatch := false
	var negotiating, detailed, sideband, tags bool
	opt := standardPack()
	opt.ofs = false
	src = io.LimitReader(src, maxControlBytes+1)
	for {
		row, err := nextPacket(src)
		if err != nil {
			if !stateful && err == io.EOF && negotiating {
				if depth.requested() && !haveBatch {
					return nil
				}
				_, err = io.WriteString(dst, reply.String()+packet("NAK\n"))
			}
			return err
		}
		if row == nil {
			if len(wants) == 0 {
				if stateful {
					return nil
				}
				return errProtocol
			}
			if !negotiating {
				if err := depth.negotiate(r, wants, dst, false); err != nil {
					return err
				}
				negotiating = true
				continue
			}
			// Git alternates batches of haves and ACKs on a persistent stream.
			if _, err = io.WriteString(dst, reply.String()+packet("NAK\n")); err != nil || !stateful {
				return err
			}
			reply.Reset()
			continue
		}
		if !negotiating {
			if found, err := depth.option(strings.TrimSuffix(string(row), "\n")); found {
				if err != nil {
					return err
				}
				continue
			}
		}
		fields := strings.Fields(string(row))
		if len(fields) == 1 && fields[0] == "done" && negotiating {
			break
		}
		if len(fields) < 2 || !r.validID(fields[1]) {
			return errProtocol
		}
		id := fields[1]
		switch {
		case fields[0] == "want" && !negotiating && r.allowWant(id, allowed):
			wants = append(wants, id)
			for _, cap := range fields[2:] {
				switch cap {
				case "side-band-64k":
					sideband = true
				case "ofs-delta":
					opt.ofs = true
				case "include-tag":
					tags = true
				case "deepen-relative":
					depth.relative = true
				case "multi_ack_detailed":
					detailed = true
				}
			}
		case fields[0] == "have" && negotiating && len(fields) == 2:
			haveBatch = true
			if _, err := r.getCommit(id); err == nil && !have[id] {
				have[id] = true
				common = id
				if detailed {
					reply.WriteString(packet("ACK " + id + " common\n"))
				}
			}
		default:
			return errProtocol
		}
	}
	if common != "" {
		reply.WriteString(packet("ACK " + common + "\n"))
	} else {
		reply.WriteString(packet("NAK\n"))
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
	if _, err = io.WriteString(dst, reply.String()); err != nil {
		return err
	}
	if sideband {
		return r.writeBanded(dst, ids, opt)
	}
	_, err = r.writePack(dst, ids, opt, nil)
	return err
}
