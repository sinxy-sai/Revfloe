package vcs

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var mailBoundary = regexp.MustCompile("(?m)^From (?:[0-9a-f]{40}|[0-9a-f]{64}) .+\\n")
var mailPrefix = regexp.MustCompile("^\\[[^\\]]*\\][[:space:]]*")
var fileSlug = regexp.MustCompile("[^a-zA-Z0-9._]+")

type mailItem struct{ Message, Author, Patch string }

func readMailbox(args []string) ([]mailItem, error) {
	inputs, e := patchData(args)
	if e != nil {
		return nil, e
	}
	var result []mailItem
	for _, input := range inputs {
		for _, part := range mailBoundary.Split(input, -1) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			msg, e := mail.ReadMessage(strings.NewReader(part))
			if e != nil {
				return nil, e
			}
			addr, e := mail.ParseAddress(msg.Header.Get("From"))
			if e != nil {
				return nil, e
			}
			date, e := msg.Header.Date()
			if e != nil {
				return nil, e
			}
			subject, e := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
			if e != nil {
				return nil, e
			}
			if strings.ContainsAny(addr.Name+addr.Address, "<>\r\n\x00") || strings.ContainsAny(subject, "\n\r\x00") {
				return nil, errPatch
			}
			subject = mailPrefix.ReplaceAllString(subject, "")
			body := msg.Body
			switch strings.ToLower(msg.Header.Get("Content-Transfer-Encoding")) {
			case "quoted-printable":
				body = quotedprintable.NewReader(body)
			case "base64":
				body = base64.NewDecoder(base64.StdEncoding, body)
			}
			data, e := io.ReadAll(body)
			if e != nil {
				return nil, e
			}
			text := strings.ReplaceAll(string(data), "\r\n", "\n")
			i := strings.Index("\n"+text, "\ndiff --git ")
			if i < 0 {
				return nil, errors.New("mail has no patch")
			}
			prefix := text[:i]
			if j := strings.LastIndex("\n"+prefix, "\n---\n"); j >= 0 {
				prefix = prefix[:j]
			}
			if prefix = strings.TrimSpace(prefix); prefix != "" {
				subject += "\n\n" + prefix
			}
			if addr.Name == "" {
				addr.Name = addr.Address
			}
			author := fmt.Sprintf("%s <%s> %d %s", addr.Name, addr.Address, date.Unix(), date.Format("-0700"))
			if _, e = parsePatch(text[i:], nil); e != nil {
				return nil, e
			}
			result = append(result, mailItem{subject, author, text[i:]})
		}
	}
	if len(result) == 0 {
		return nil, errors.New("empty mailbox")
	}
	return result, nil
}
func (r *repo) formatPatches(args []string, o options, w io.Writer) error {
	if len(args) == 0 {
		args = []string{"HEAD"}
	}
	if len(args) == 1 && !strings.Contains(args[0], "..") && !o.has("-n") && !o.has("--max-count") && !o.has("--root") {
		args[0] += "..HEAD"
	}
	o["--no-merges"] = ""
	o["--reverse"] = ""
	vs, e := r.walkHistory(args, o)
	if e != nil {
		return e
	}
	dir := o.get("-o", o.get("--output-directory", "."))
	if !o.has("--stdout") {
		if e = os.MkdirAll(dir, 0755); e != nil {
			return e
		}
	}
	prefix := o.get("--subject-prefix", "PATCH")
	if unsafeText(prefix) {
		return errors.New("invalid subject prefix")
	}
	for i, v := range vs {
		var buf bytes.Buffer
		a := parseIdentity(v.c.author)
		title, body, _ := strings.Cut(v.c.message, "\n")
		if strings.ContainsAny(title+a.name+a.email, "\r\n\x00") {
			return errPatch
		}
		from := (&mail.Address{Name: a.name, Address: a.email}).String()
		tag := prefix
		if len(vs) > 1 {
			tag += fmt.Sprintf(" %d/%d", i+1, len(vs))
		}
		fmt.Fprintf(&buf, "From %s Mon Sep 17 00:00:00 2001\nFrom: %s\nDate: %s\nSubject: [%s] %s\nMIME-Version: 1.0\nContent-Type: text/plain; charset=UTF-8\nContent-Transfer-Encoding: 8bit\n\n", v.id, from, a.date.Format(time.RFC1123Z), tag, mime.QEncoding.Encode("utf-8", title))
		if body = strings.Trim(body, "\n"); body != "" {
			fmt.Fprintln(&buf, body)
		}
		fmt.Fprintln(&buf, "---")
		left, e := r.files(firstParent(v.c))
		if e != nil {
			return e
		}
		right, e := r.files(v.c.tree)
		if e != nil {
			return e
		}
		if e = r.diffTrees(&buf, options{"--binary": "", "--full-index": ""}, left, right, nil, nil, v.paths...); e != nil {
			return e
		}
		if !o.has("--no-signature") {
			fmt.Fprint(&buf, "-- \nRevfloe "+version+"\n\n")
		}
		if o.has("--stdout") {
			if _, e = buf.WriteTo(w); e != nil {
				return e
			}
			continue
		}
		slug := strings.Trim(fileSlug.ReplaceAllString(title, "-"), ".-")
		if slug == "" {
			slug = "patch"
		}
		file := filepath.Join(dir, fmt.Sprintf("%04d-%.64s.patch", i+1, slug))
		f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return e
		}
		_, err := buf.WriteTo(f)
		e = f.Close()
		if err != nil {
			return err
		}
		if e != nil {
			return e
		}
		fmt.Fprintln(w, file)
	}
	return nil
}

// Stable patch IDs add per-file digests as little-endian integers. Neither
// blob names nor the line numbers and function labels on @@ lines enter it.
func patchIDs(in io.Reader, o options, w io.Writer) error {
	raw, e := io.ReadAll(io.LimitReader(in, maxObject+1))
	if e != nil {
		return e
	}
	if len(raw) > maxObject {
		return errPatch
	}
	stable := o.has("--stable") || o.has("--verbatim")
	empty := strings.Repeat("0", 40)
	id := empty
	var sum [sha1.Size]byte
	h := sha1.New()
	active, had, ended := false, false, false
	add := func() {
		carry := 0
		for i, b := range h.Sum(nil) {
			v := int(sum[i]) + int(b) + carry
			sum[i] = byte(v)
			carry = v >> 8
		}
		h.Reset()
	}
	flush := func() {
		if !had {
			return
		}
		if active {
			add()
		}
		fmt.Fprintf(w, "%x %s\n", sum, id)
		clear(sum[:])
		active, had, ended = false, false, false
	}
	write := func(s string) {
		if !o.has("--verbatim") {
			s = strings.Join(strings.Fields(s), "")
		}
		io.WriteString(h, s)
	}
	ll := lines(raw)
	var ids string
	for i := 0; i < len(ll); i++ {
		s := ll[i]
		fields := strings.Fields(s)
		if len(fields) > 0 {
			f := fields[0]
			if (f == "commit" || f == "From" || f == "diff-tree") && len(fields) > 1 {
				f = fields[1]
			}
			if validOID(f) {
				flush()
				id = f
				continue
			}
		}
		if strings.HasPrefix(s, "diff ") {
			if stable && active {
				add()
			}
			active, had, ended = true, true, false
			ids = ""
			write(s)
			continue
		}
		if !active || ended {
			continue
		}
		if strings.HasPrefix(s, "index ") && len(fields) > 1 {
			ids = strings.ReplaceAll(fields[1], "..", "")
			continue
		}
		if strings.HasPrefix(s, "GIT binary patch") || strings.HasPrefix(s, "Binary files ") {
			write(ids)
			ended = true
			continue
		}
		if strings.HasPrefix(s, "@@ ") {
			_, n, err := parseFragment(ll[i:])
			if err != nil {
				return err
			}
			for _, v := range ll[i+1 : i+n] {
				if !strings.HasPrefix(v, "\\ ") || o.has("--verbatim") {
					write(v)
				}
			}
			i += n - 1
			ended = i+1 >= len(ll) || !strings.HasPrefix(ll[i+1], "@@ ")
			continue
		}
		if strings.TrimSpace(s) == "" || s == "-- \n" {
			ended = true
			continue
		}
		write(s)
	}
	flush()
	return nil
}

// Patch equivalence ignores commit metadata and line offsets. Keep both
// sides if a patch occurs more than once on the same side of the fork.
func (r *repo) patchEquivalence(nodes map[string]*revision) (map[string]bool, error) {
	masks := map[string]int{}
	byID := map[string]string{}
	for id, v := range nodes {
		if len(v.c.parents) > 1 {
			continue
		}
		a, e := r.files(firstParent(v.c))
		if e != nil {
			return nil, e
		}
		b, e := r.files(v.c.tree)
		if e != nil {
			return nil, e
		}
		var patch, digest bytes.Buffer
		if e = r.diffTrees(&patch, options{"--binary": "", "--no-renames": ""}, a, b, nil, nil); e != nil {
			return nil, e
		}
		if e = patchIDs(&patch, options{"--stable": ""}, &digest); e != nil {
			return nil, e
		}
		key := digest.String()
		side := 1
		if v.side == ">" {
			side = 2
		}
		masks[key] |= side
		byID[id] = key
	}
	same := map[string]bool{}
	for id, k := range byID {
		same[id] = masks[k] == 3
	}
	return same, nil
}
