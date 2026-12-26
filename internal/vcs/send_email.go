package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Send through an explicitly configured sendmail-compatible executable.
// Never inherit envelope recipients or command options from patch headers.
func (r *repo) sendEmail(a []string, o options, w io.Writer) error {
	if len(a) == 0 {
		return errors.New("expected patch files")
	}
	server := o.get("--smtp-server", r.setting("sendemail", "smtpserver"))
	dry := o.has("--dry-run")
	if !dry && !filepath.IsAbs(server) {
		return errors.New("specify an absolute sendmail path with --smtp-server")
	}
	var recipients []string
	headers := map[string]string{}
	for _, key := range []string{"to", "cc"} {
		raw := o.get("--"+key, r.setting("sendemail", key))
		if raw == "" {
			continue
		}
		for _, v := range strings.Split(raw, "\x00") {
			if strings.ContainsAny(v, "\r\n") {
				return errors.New("invalid recipient")
			}
			addresses, e := mail.ParseAddressList(v)
			if e != nil {
				return e
			}
			for _, addr := range addresses {
				if strings.HasPrefix(addr.Address, "-") {
					return errors.New("invalid recipient")
				}
				if headers[key] != "" {
					headers[key] += ", "
				}
				headers[key] += addr.String()
				recipients = append(recipients, addr.Address)
			}
		}
	}
	if len(recipients) == 0 {
		return errors.New("specify --to or --cc")
	}
	inputs, e := patchData(a)
	if e != nil {
		return e
	}
	var messages [][]byte
	for _, input := range inputs {
		for _, part := range mailBoundary.Split(input, -1) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			msg, e := mail.ReadMessage(strings.NewReader(part))
			if e != nil {
				return e
			}
			author, e := mail.ParseAddress(msg.Header.Get("From"))
			if e != nil {
				return e
			}
			from, e := mail.ParseAddress(o.get("--from", author.String()))
			if e != nil {
				return e
			}
			var b bytes.Buffer
			fmt.Fprintln(&b, "From:", from.String())
			if headers["to"] != "" {
				fmt.Fprintln(&b, "To:", headers["to"])
			}
			if headers["cc"] != "" {
				fmt.Fprintln(&b, "Cc:", headers["cc"])
			}
			if msg.Header.Get("Subject") == "" {
				return errors.New("missing patch subject")
			}
			for _, name := range []string{"Subject", "Date", "Message-ID", "In-Reply-To", "References", "MIME-Version", "Content-Type", "Content-Transfer-Encoding"} {
				if v := msg.Header.Get(name); v != "" {
					if strings.ContainsAny(v, "\n\r\x00") {
						return errors.New("invalid mail header")
					}
					fmt.Fprintf(&b, "%s: %s\n", name, v)
				}
			}
			fmt.Fprintln(&b)
			if from.Address != author.Address {
				fmt.Fprintf(&b, "From: %s\n\n", author.String())
			}
			if _, e = io.Copy(&b, msg.Body); e != nil {
				return e
			}
			messages = append(messages, b.Bytes())
		}
	}
	if len(messages) == 0 {
		return errors.New("no patches")
	}
	for _, b := range messages {
		if dry {
			if _, e = w.Write(b); e != nil {
				return e
			}
			continue
		}
		cmd := exec.Command(server, append([]string{"-i", "--"}, recipients...)...)
		cmd.Stdin = bytes.NewReader(b)
		cmd.Stderr = os.Stderr
		if e = cmd.Run(); e != nil {
			return e
		}
	}
	return nil
}
