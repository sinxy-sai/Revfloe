package vcs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const lfsMedia = "application/vnd.git-lfs+json"

type lfsAction struct {
	Href   string
	Header map[string]string
}
type lfsResult struct {
	Transfer string
	Objects  []struct {
		lfsPointer
		Actions map[string]lfsAction
		Error   *struct{ Code int }
	}
}

func (r *repo) lfsTransfer(p lfsPointer, remote string, push bool) error {
	if !push && exists(r.lfsPath(p)) {
		f, err := r.lfsOpen(p)
		if err != nil {
			return err
		}
		return f.Close()
	}
	target := r.config(remoteSection(remote), "lfsurl")
	if target == "" {
		target = r.config("lfs", "url")
	}
	override := target != ""
	if !override {
		loc, err := r.remoteLocation(remote, push)
		if err != nil {
			return err
		}
		target = loc
	}
	ep, err := remoteEndpoint(target)
	if err != nil {
		return err
	}
	if ep.scheme == "ssh" {
		if r.setting("lfs", "sshtransfer") == "never" {
			return errors.New("LFS SSH transport disabled")
		}
		return withLFSSSH(ep, push, func(s *lfsWire) error { return r.sshObject(s, p, push) })
	}
	if ep.scheme == "" {
		peer, err := openRepo(ep.location, false)
		if err != nil {
			return err
		}
		src, dst := peer, r
		if push {
			src, dst = r, peer
		}
		if exists(dst.lfsPath(p)) {
			f, err := dst.lfsOpen(p)
			if err != nil {
				return err
			}
			return f.Close()
		}
		f, err := src.lfsOpen(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = dst.lfsIngest(f, &p, true)
		return err
	}
	if ep.scheme != "https" && ep.scheme != "http" {
		return errors.New("configure an HTTPS lfs.url for this remote transport")
	}
	h, err := newHTTPPeer(ep)
	if err != nil {
		return err
	}
	if !override {
		h.location += "/info/lfs"
	}
	operation := "download"
	if push {
		operation = "upload"
	}
	body, err := json.Marshal(map[string]any{"operation": operation, "transfers": []string{"basic"}, "objects": []lfsPointer{p}})
	if err != nil {
		return err
	}
	res, err := h.lfsRequest("POST", lfsAction{Href: h.location + "/objects/batch"}, body, nil, true)
	if err != nil {
		return err
	}
	var batch lfsResult
	err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&batch)
	res.Body.Close()
	if err != nil || batch.Transfer != "" && batch.Transfer != "basic" || len(batch.Objects) != 1 || batch.Objects[0].lfsPointer != p {
		return errors.New("invalid LFS batch response")
	}
	obj := batch.Objects[0]
	if obj.Error != nil {
		return fmt.Errorf("LFS object %s unavailable (%d)", p.OID, obj.Error.Code)
	}
	act, ok := obj.Actions[operation]
	if push {
		if !ok {
			return nil
		}
		f, err := r.lfsOpen(p)
		if err != nil {
			return err
		}
		defer f.Close()
		res, err = h.lfsRequest("PUT", act, nil, f, false)
		if err != nil {
			return err
		}
		res.Body.Close()
		if verify, ok := obj.Actions["verify"]; ok {
			payload, _ := json.Marshal(p)
			res, err = h.lfsRequest("POST", verify, payload, nil, false)
			if err != nil {
				return err
			}
			res.Body.Close()
		}
		return nil
	}
	if !ok {
		return errors.New("no LFS download action")
	}
	res, err = h.lfsRequest("GET", act, nil, nil, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = r.lfsIngest(res.Body, &p, true)
	return err
}

// Object servers may be separate from the batch endpoint. Never forward
// repository credentials across origins or follow unsolicited redirects.
func (h *httpPeer) lfsRequest(method string, a lfsAction, body []byte, file *os.File, batch bool) (*http.Response, error) {
	u, err := url.Parse(a.Href)
	if err != nil || u.User != nil || u.Host == "" || u.Fragment != "" {
		return nil, errRemote
	}
	origin, err := url.Parse(h.location)
	if err != nil {
		return nil, errRemote
	}
	same := strings.EqualFold(u.Host, origin.Host) && u.Scheme == origin.Scheme
	if u.Scheme != "https" && !(same && u.Scheme == "http") {
		return nil, errRemote
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	} else if file != nil {
		rdr = file
	}
	req, err := http.NewRequest(method, a.Href, rdr)
	if err != nil {
		return nil, errRemote
	}
	if body != nil {
		req.Header.Set("Content-Type", lfsMedia)
		req.Header.Set("Accept", lfsMedia)
	}
	if file != nil {
		st, err := file.Stat()
		if err != nil {
			return nil, err
		}
		req.ContentLength = st.Size()
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if same && u.Scheme == "https" {
		if h.auth.token != "" {
			req.Header.Set("Authorization", "Bearer "+h.auth.token)
		} else if h.auth.user != "" {
			req.SetBasicAuth(h.auth.user, h.auth.password)
		}
	}
	for k, v := range a.Header {
		switch strings.ToLower(k) {
		case "host", "content-length", "transfer-encoding", "connection", "proxy-authorization", "cookie":
			return nil, errRemote
		}
		if unsafeText(k+v) || u.Scheme != "https" && strings.EqualFold(k, "authorization") {
			return nil, errRemote
		}
		req.Header.Set(k, v)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return nil, errors.New("LFS transfer failed")
	}
	if batch && res.StatusCode == 401 && u.Scheme == "https" && !h.auth.ready() {
		res.Body.Close()
		cfg := credentialSettings(h.addr)
		h.auth, err = cfg.fill(h.addr)
		if err != nil || !h.auth.ready() {
			return nil, errCredential
		}
		return h.lfsRequest(method, a, body, nil, false)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, fmt.Errorf("LFS %s HTTP %d", method, res.StatusCode)
	}
	return res, nil
}
