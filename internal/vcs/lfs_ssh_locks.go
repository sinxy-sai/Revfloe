package vcs

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

func sshLockFields(l *fileLock) []string {
	return []string{"id=" + l.ID, "path=" + l.Path, "locked-at=" + l.Locked, "ownername=" + l.Owner.Name}
}

func (r *repo) serveSSHLock(s *lfsWire, upload bool, cmd, id string, args map[string]string) error {
	const owner = "Revfloe"
	if cmd == "list-lock" {
		res, err := r.changeLocks("locks", args["path"], args["id"], owner, false)
		if err != nil {
			return s.send("status 400", nil, nil)
		}
		// Each attribute occupies a packet, even for paths containing spaces.
		if _, err = io.WriteString(s.out, packet("status 200\n")+"0001"); err != nil {
			return err
		}
		for _, l := range res.Locks {
			side := "theirs"
			if l.Owner.Name == owner {
				side = "ours"
			}
			for _, line := range []string{"lock " + l.ID, "path " + l.ID + " " + l.Path, "locked-at " + l.ID + " " + l.Locked, "ownername " + l.ID + " " + l.Owner.Name, "owner " + l.ID + " " + side} {
				if strings.ContainsAny(line, "\r\n\x00") || len(line) > maxPacket-5 {
					return errProtocol
				}
				if _, err = io.WriteString(s.out, packet(line+"\n")); err != nil {
					return err
				}
			}
		}
		_, err = io.WriteString(s.out, "0000")
		return err
	}
	if !upload {
		return s.send("status 403", nil, nil)
	}
	path := args["path"]
	if cmd == "lock" && (id != "" || path == "" || len(path) > maxPacket-100) || cmd == "unlock" && (id == "" || path != "") {
		return s.send("status 400", nil, nil)
	}
	res, e := r.changeLocks(cmd, path, id, owner, gitTrue(args["force"]))
	if errors.Is(e, errLocked) {
		return s.send("status 409", sshLockFields(res.Lock), nil)
	}
	if e != nil {
		return s.send("status 400", nil, nil)
	}
	if cmd == "lock" {
		return s.send("status 201", sshLockFields(res.Lock), nil)
	}
	return s.send("status 200", nil, nil)
}

func (s *lfsWire) sshLocks(op, path, id string, force bool) (res lockResult, err error) {
	if !s.locking {
		return res, errors.New("LFS server did not advertise locking")
	}
	if op == "lock" {
		meta, _, e := s.control("lock", []string{"path=" + path}, nil)
		if e != nil {
			return res, e
		}
		if meta["path"] != path || meta["id"] == "" {
			return res, errProtocol
		}
		res.Lock = &fileLock{meta["id"], path, meta["locked-at"], lockOwner{meta["ownername"]}}
		return res, nil
	}
	if op == "unlock" {
		if id == "" {
			list, e := s.sshLocks("locks", path, "", false)
			if e != nil {
				return res, e
			}
			if len(list.Locks) != 1 || list.Locks[0].Path != path {
				return res, errors.New("expected one matching lock")
			}
			id = list.Locks[0].ID
		}
		if strings.ContainsAny(id, " \t\r\n\x00") {
			return res, errProtocol
		}
		_, _, err = s.control("unlock "+id, []string{fmt.Sprintf("force=%t", force)}, nil)
		res.Lock = &fileLock{ID: id, Path: path}
		return res, err
	}
	cursor := ""
	seen := map[string]bool{}
	for {
		args := []string{}
		if path != "" {
			args = append(args, "path="+path)
		}
		if id != "" {
			args = append(args, "id="+id)
		}
		if cursor != "" {
			args = append(args, "cursor="+cursor)
		}
		meta, text, e := s.control("list-lock", args, nil)
		if e != nil {
			return res, e
		}
		if e = parseSSHLocks(&res, text, op == "verify"); e != nil {
			return res, e
		}
		cursor = meta["next-cursor"]
		if cursor == "" {
			return res, nil
		}
		if seen[cursor] || len(seen) >= 10000 {
			return res, errProtocol
		}
		seen[cursor] = true
	}
}

func parseSSHLocks(res *lockResult, text string, verify bool) error {
	var lock fileLock
	side := ""
	finish := func() error {
		if lock.ID == "" {
			return nil
		}
		if safeName(lock.Path) != nil || lock.Locked == "" {
			return errProtocol
		}
		switch {
		case !verify:
			res.Locks = append(res.Locks, lock)
		case side == "ours":
			res.Ours = append(res.Ours, lock)
		case side == "theirs":
			res.Theirs = append(res.Theirs, lock)
		default:
			return errProtocol
		}
		return nil
	}
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		key, rest, ok := strings.Cut(line, " ")
		if !ok {
			return errProtocol
		}
		if key == "lock" {
			if e := finish(); e != nil {
				return e
			}
			if rest == "" || strings.ContainsAny(rest, " \t\r\x00") {
				return errProtocol
			}
			lock = fileLock{ID: rest}
			side = ""
			continue
		}
		id, value, ok := strings.Cut(rest, " ")
		if !ok || lock.ID == "" || id != lock.ID {
			return errProtocol
		}
		switch key {
		case "path":
			lock.Path = value
		case "locked-at":
			lock.Locked = value
		case "ownername":
			lock.Owner.Name = value
		case "owner":
			side = value
		}
	}
	return finish()
}
