package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func packet(data string) string { return fmt.Sprintf("%04x%s", len(data)+4, data) }

func readPacket(data []byte) ([]byte, []byte, error) {
	if len(data) < 4 {
		return nil, nil, io.ErrUnexpectedEOF
	}
	n, err := strconv.ParseUint(string(data[:4]), 16, 16)
	if err != nil {
		return nil, nil, err
	}
	if n == 0 {
		return nil, data[4:], nil
	}
	if n < 4 || n > uint64(len(data)) {
		return nil, nil, errors.New("bad Git pkt-line")
	}
	return data[4:n], data[n:], nil
}

// Smart HTTP, protocol v0, without side-band multiplexing.
func request(location, service string, body []byte) ([]byte, error) {
	method, endpoint := "GET", location+"/info/refs?service="+service
	if body != nil {
		method, endpoint = "POST", location+"/"+service
	}
	req, err := http.NewRequest(method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Revfloe/"+version)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-"+service+"-request")
		req.Header.Set("Accept", "application/x-"+service+"-result")
	}
	if user := os.Getenv("REVFLOE_HTTP_USER"); user != "" && req.URL.Scheme == "https" && os.Getenv("REVFLOE_HTTP_HOST") == req.URL.Host {
		req.SetBasicAuth(user, os.Getenv("REVFLOE_HTTP_PASSWORD"))
	}
	client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", service, resp.Status)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-"+service+"-") {
		return nil, errors.New("expected smart HTTP response")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxObject+1))
	if len(data) > maxObject {
		return nil, errors.New("HTTP response too large")
	}
	return data, err
}

func advertise(location, service string) (map[string]string, string, error) {
	data, err := request(location, service, nil)
	if err != nil {
		return nil, "", err
	}
	refs := map[string]string{}
	head := ""
	for len(data) > 0 {
		var row []byte
		row, data, err = readPacket(data)
		if err != nil {
			return nil, "", err
		}
		if len(row) == 0 || row[0] == '#' {
			continue
		}
		record, caps, _ := strings.Cut(strings.TrimSpace(string(row)), "\x00")
		for _, cap := range strings.Fields(caps) {
			if strings.HasPrefix(cap, "symref=HEAD:") {
				head = strings.TrimPrefix(cap, "symref=HEAD:")
			}
			if strings.HasPrefix(cap, "object-format=") && cap != "object-format=sha1" {
				return nil, "", errors.New("only SHA-1 repositories supported")
			}
		}
		id, ref, ok := strings.Cut(record, " ")
		if !ok || !validOID(id) {
			return nil, "", errors.New("bad ref advertisement")
		}
		if strings.HasSuffix(ref, "^{}") || ref == "capabilities^{}" {
			continue
		}
		if err = validRef(ref); err != nil {
			return nil, "", err
		}
		refs[ref] = id
	}
	if head == "" && refs["HEAD"] != "" {
		for _, ref := range keys(refs) {
			if strings.HasPrefix(ref, "refs/heads/") && refs[ref] == refs["HEAD"] {
				head = ref
				break
			}
		}
	}
	return refs, head, nil
}

func (r *repo) httpFetch(location string, wants []string) error {
	want := map[string]bool{}
	for _, id := range wants {
		want[id] = true
	}
	var body strings.Builder
	for i, id := range keys(want) {
		cap := ""
		if i == 0 {
			cap = " ofs-delta"
		}
		body.WriteString(packet("want " + id + cap + "\n"))
	}
	body.WriteString("0000")
	refs, err := r.refs()
	if err != nil {
		return err
	}
	for _, name := range keys(refs) {
		if strings.HasPrefix(name, "refs/heads/") || strings.HasPrefix(name, "refs/remotes/") {
			body.WriteString(packet("have " + refs[name] + "\n"))
		}
	}
	body.WriteString(packet("done\n"))
	data, err := request(location, "git-upload-pack", []byte(body.String()))
	if err != nil {
		return err
	}
	for !bytes.HasPrefix(data, []byte("PACK")) {
		var line []byte
		line, data, err = readPacket(data)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(line, []byte("ERR ")) {
			return errors.New(string(line))
		}
	}
	return r.unpack(data)
}

func (r *repo) httpPush(loc, ref, old, tip string, ids []string) error {
	if old == "" {
		old = strings.Repeat("0", 40)
	}
	pack, err := r.pack(ids)
	if err != nil {
		return err
	}
	command := packet(old+" "+tip+" "+ref+"\x00report-status\n") + "0000"
	data, err := request(loc, "git-receive-pack", append([]byte(command), pack...))
	if err != nil {
		return err
	}
	ok := false
	for len(data) > 0 {
		var row []byte
		row, data, err = readPacket(data)
		if err != nil {
			return err
		}
		if row == nil {
			continue
		}
		text := strings.TrimSpace(string(row))
		switch text {
		case "unpack ok":
		case "ok " + ref:
			ok = true
		default:
			return fmt.Errorf("push rejected: %s", text)
		}
	}
	if !ok {
		return errors.New("push not acknowledged")
	}
	return nil
}
