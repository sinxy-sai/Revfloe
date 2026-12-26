package vcs

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
)

type httpPeer struct {
	location string
	client   *http.Client
	addr     credential
	auth     credential
	helpers  *credentials
	approved bool
}

func newHTTPPeer(e endpoint) (*httpPeer, error) {
	client := &http.Client{Timeout: transferTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h := &httpPeer{location: e.location, client: client}
	if e.scheme != "https" {
		return h, nil
	}
	addr, err := newCredential(e.location)
	if err != nil {
		return nil, err
	}
	h.addr = addr
	if addr.host == os.Getenv("REVFLOE_HTTP_HOST") {
		c := addr
		c.user, c.password, c.token = os.Getenv("REVFLOE_HTTP_USER"), os.Getenv("REVFLOE_HTTP_PASSWORD"), os.Getenv("REVFLOE_HTTP_TOKEN")
		if c.user != "" || c.password != "" || c.token != "" {
			if !c.ready() || unsafeText(c.user+c.password+c.token) || strings.Contains(c.user, ":") || strings.Contains(c.token, " ") || c.token != "" && (c.user != "" || c.password != "") {
				return nil, errCredential
			}
			h.auth = c
		}
	}
	ca := os.Getenv("REVFLOE_SSL_CAINFO")
	if ca == "" {
		ca = os.Getenv("GIT_SSL_CAINFO")
	}
	if ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, errors.New("cannot read HTTPS CA file")
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid HTTPS CA file")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		transport.DisableKeepAlives = true
		client.Transport = transport
	}
	return h, nil
}

// Only request a credential for schemes understood by this client. Some
// Smart HTTP servers omit the challenge, so retain that compatibility case.
func challenges(headers []string) (basic, bearer bool) {
	if len(headers) == 0 {
		return true, true
	}
	for _, line := range headers {
		for _, part := range strings.Split(line, ",") {
			scheme, _, _ := strings.Cut(strings.TrimSpace(part), " ")
			switch strings.ToLower(scheme) {
			case "basic":
				basic = true
			case "bearer":
				bearer = true
			}
		}
	}
	return
}

// A 401 challenge may happen on discovery or only on POST. Recreate the
// stream once on a first unauthenticated 401, never on I/O errors or 403.
func (h *httpPeer) request(service string, version int, write func(io.Writer) error, read func(io.Reader) error) error {
	suffix := "advertisement"
	if write != nil {
		suffix = "result"
	}
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := h.send(service, version, write)
		if err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			resp.Body.Close()
			if h.addr.host == "" {
				return errors.New("authentication requires HTTPS")
			}
			if h.auth.ready() || attempt > 0 {
				if h.helpers != nil {
					h.helpers.notify("erase", h.auth)
				}
				return errors.New("HTTPS authentication failed (401)")
			}
			basic, bearer := challenges(resp.Header.Values("WWW-Authenticate"))
			if !basic && !bearer {
				return errors.New("HTTPS service requires an unsupported authentication scheme")
			}
			cfg := credentialSettings(h.addr)
			h.helpers = &cfg
			h.auth, err = cfg.fill(h.addr)
			if err != nil {
				return err
			}
			if h.auth.token != "" && !bearer || h.auth.token == "" && !basic {
				return errors.New("credential does not match HTTPS authentication challenge")
			}
			continue
		case http.StatusOK:
		default:
			resp.Body.Close()
			return fmt.Errorf("%s: HTTP %d %s", service, resp.StatusCode, http.StatusText(resp.StatusCode))
		}
		defer resp.Body.Close()
		typ, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if err != nil || typ != "application/x-"+service+"-"+suffix {
			return errors.New("expected Git Smart HTTP " + suffix)
		}
		if err = read(resp.Body); err != nil {
			return err
		}
		if write != nil {
			if err = responseTail(resp.Body, version == 2); err != nil {
				return err
			}
		}
		if h.helpers != nil && !h.approved {
			h.approved = true
			// Storage is best effort. Reporting a successful remote update as
			// failed because a keychain is locked could cause an unsafe retry.
			h.helpers.notify("store", h.auth)
		}
		return nil
	}
	return errors.New("HTTPS authentication failed")
}

func (h *httpPeer) send(service string, proto int, write func(io.Writer) error) (*http.Response, error) {
	method, target := "GET", h.location+"/info/refs?service="+service
	var reader *io.PipeReader
	var writer *io.PipeWriter
	var body io.Reader
	if write != nil {
		method, target = "POST", h.location+"/"+service
		reader, writer = io.Pipe()
		body = reader
	}
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return nil, errRemote
	}
	req.Header.Set("User-Agent", "Revfloe/"+version)
	req.Header.Set("Pragma", "no-cache")
	if proto > 0 {
		req.Header.Set("Git-Protocol", fmt.Sprintf("version=%d", proto))
	}
	if h.auth.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.auth.token)
	} else if h.auth.user != "" {
		req.SetBasicAuth(h.auth.user, h.auth.password)
	}
	var done chan error
	if write != nil {
		req.Header.Set("Content-Type", "application/x-"+service+"-request")
		req.Header.Set("Accept", "application/x-"+service+"-result")
		done = make(chan error, 1)
		go func() {
			err := write(writer)
			writer.CloseWithError(err)
			done <- err
		}()
	} else {
		req.Header.Set("Accept", "application/x-"+service+"-advertisement")
	}
	resp, err := h.client.Do(req)
	// Stop and join the producer, including on early authentication failures.
	if done != nil {
		reader.Close()
		werr := <-done
		if werr != nil && (resp == nil || resp.StatusCode == http.StatusOK) {
			if resp != nil {
				resp.Body.Close()
			}
			if !errors.Is(werr, io.ErrClosedPipe) || err == nil {
				return nil, werr
			}
		}
	}
	if err != nil {
		// A URL error may contain a redirect Location or proxy userinfo.
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, errors.New("Git HTTP request timed out")
		}
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return nil, errors.New("HTTPS certificate verification failed")
		}
		return nil, errors.New("Git HTTP connection failed; check address, proxy and TLS settings")
	}
	return resp, nil
}
