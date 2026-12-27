package vcs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

const transferTimeout = 30 * time.Minute

// The transport owns only a byte stream. Git packet framing, negotiation
// and pack verification always run in the Revfloe process.
type duplex struct {
	src        *bufio.Reader
	dst        io.Writer
	closeWrite func() error
	end        func(abort bool) error
}

func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if k == "GIT_PROTOCOL" || strings.HasPrefix(k, "REVFLOE_HTTP_") || strings.HasPrefix(k, "REVFLOE_SERVE_") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func sshArgs(e endpoint, service string, v int) []string {
	args := []string{"-T", "-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no"}
	if v > 0 {
		args = append(args, "-o", "SendEnv=GIT_PROTOCOL")
	}
	if e.port != "" {
		args = append(args, "-p", e.port)
	}
	if e.user != "" {
		args = append(args, "-l", e.user)
	}
	// OpenSSH passes the final argument to the remote login shell. Only a
	// fixed Git service name and one single-quoted repository argument enter it.
	quoted := "'" + strings.ReplaceAll(e.path, "'", "'\\''") + "'"
	return append(args, "--", e.host, service+" "+quoted)
}

// Git users commonly specify an identity file or a separate SSH config in
// GIT_SSH_COMMAND. Support quoting and literal arguments, without invoking
// a command interpreter, doing variable expansion or reading core.sshCommand.
func sshCommand() ([]string, error) {
	if p := os.Getenv("REVFLOE_SSH"); p != "" {
		return []string{p}, nil
	}
	raw := os.Getenv("GIT_SSH_COMMAND")
	if raw == "" {
		if p := os.Getenv("GIT_SSH"); p != "" {
			return []string{p}, nil
		}
		return []string{"ssh"}, nil
	}
	return literalArgs(raw)
}

func literalArgs(raw string) ([]string, error) {
	err := errors.New("expected an executable and literal arguments")
	var words []string
	var word strings.Builder
	var quote rune
	push := func() {
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	for _, ch := range raw {
		switch {
		case ch == '\r' || ch == '\n' || ch == 0:
			return nil, err
		case quote != 0:
			if ch == quote {
				quote = 0
			} else {
				word.WriteRune(ch)
			}
		case ch == '\'' || ch == '"':
			quote = ch
		case ch == ' ' || ch == '\t':
			push()
		case strings.ContainsRune(";&|$<>`", ch):
			return nil, err
		default:
			word.WriteRune(ch)
		}
	}
	push()
	if quote != 0 || len(words) == 0 {
		return nil, err
	}
	return words, nil
}

func openSSH(e endpoint, service string, v int) (*duplex, error) {
	if service != uploadService && service != receiveService {
		return nil, errProtocol
	}
	return openSSHArgs(sshArgs(e, service, v), v)
}
func openSSHArgs(args []string, v int) (*duplex, error) {
	argv, err := sshCommand()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), transferTimeout)
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], args...)...)
	cmd.Env = childEnv()
	if v > 0 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("GIT_PROTOCOL=version=%d", v))
	}
	// Keep OpenSSH's native key, passphrase, agent and host-key handling.
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cancel()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		cancel()
		return nil, errors.New("cannot start OpenSSH; check PATH or REVFLOE_SSH")
	}
	return &duplex{bufio.NewReader(stdout), stdin, stdin.Close, func(abort bool) error {
		defer cancel()
		if abort {
			cancel()
			stdout.Close()
		}
		err := cmd.Wait()
		if ctx.Err() == context.DeadlineExceeded {
			return errors.New("SSH transfer timed out")
		}
		if err != nil {
			return fmt.Errorf("SSH connection or remote Git service failed: %w", err)
		}
		return nil
	}}, nil
}

func openGit(e endpoint, v int) (*duplex, error) {
	port, host := e.port, e.host
	if port == "" {
		port = "9418"
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else {
		host = net.JoinHostPort(host, port)
	}
	greeting := uploadService + " " + e.path + "\x00host=" + host + "\x00"
	if v > 0 {
		greeting += fmt.Sprintf("\x00version=%d\x00", v)
	}
	if len(greeting) > maxPacket-4 {
		return nil, errRemote
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(e.host, port), 20*time.Second)
	if err != nil {
		return nil, err
	}
	if err = conn.SetDeadline(time.Now().Add(transferTimeout)); err == nil {
		_, err = io.WriteString(conn, packet(greeting))
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &duplex{bufio.NewReader(conn), conn, conn.(*net.TCPConn).CloseWrite, func(bool) error { return conn.Close() }}, nil
}

func (s *wireSession) abort() {
	if d := s.stream; d != nil {
		s.stream = nil
		d.closeWrite()
		d.end(true)
	}
}

// Even a no-op push or ls-remote needs to terminate negotiation and reap
// the SSH process. Never publish a ref before a successful exit.
func (s *wireSession) finish() error {
	d := s.stream
	if d == nil {
		return nil
	}
	if _, err := io.WriteString(d.dst, "0000"); err != nil {
		return err
	}
	return s.complete(nil)
}

func (s *wireSession) complete(read func(io.Reader) error) error {
	d := s.stream
	if err := d.closeWrite(); err != nil {
		return err
	}
	if read != nil {
		if err := read(d.src); err != nil {
			return err
		}
	}
	if err := responseTail(d.src, s.version == 2); err != nil {
		return err
	}
	s.stream = nil
	return d.end(false)
}

func (s *wireSession) exchange(write func(io.Writer) error, read func(io.Reader) error, last bool) error {
	if s.http != nil {
		return s.http.request(s.service, s.version, write, read)
	}
	d := s.stream
	if write != nil {
		if err := write(d.dst); err != nil {
			return err
		}
	}
	if last {
		return s.complete(read)
	}
	return read(d.src)
}
