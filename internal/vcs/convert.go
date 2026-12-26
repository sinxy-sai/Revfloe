package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
)

type lineStats struct {
	lf, crlf int
	binary   bool
}

func inspectLines(b []byte) lineStats {
	var s lineStats
	visible, control := 0, 0
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch c {
		case 0:
			s.binary = true
		case '\r':
			if i+1 < len(b) && b[i+1] == '\n' {
				s.crlf++
				i++
			} else {
				s.binary = true
			}
		case '\n':
			s.lf++
		case '\b', '\t', '\f', 27:
			visible++
		default:
			if c == 26 && i == len(b)-1 {
				continue
			}
			if c == 127 || c < 32 {
				control++
			} else {
				visible++
			}
		}
	}
	s.binary = s.binary || control > visible/128
	return s
}
func (s lineStats) String() string {
	switch {
	case s.binary:
		return "-text"
	case s.lf > 0 && s.crlf > 0:
		return "mixed"
	case s.lf > 0:
		return "lf"
	case s.crlf > 0:
		return "crlf"
	default:
		return "none"
	}
}

type conversion struct {
	enabled, auto, crlf, ident bool
	charset, description       string
}

func (r *repo) conversion(a attributes) (conversion, error) {
	var c conversion
	if strings.HasPrefix(a["filter"], "=") {
		driver := a.value("filter")
		if driver != "lfs" && r.boolean("filter \""+driver+"\"", "required", false) {
			return c, fmt.Errorf("required filter %q is not supported", driver)
		}
	}
	c.ident = a["ident"] == "+"
	if a["working-tree-encoding"] == "+" {
		return c, errors.New("working-tree-encoding requires an encoding name")
	}
	if strings.HasPrefix(a["working-tree-encoding"], "=") {
		c.charset = a.value("working-tree-encoding")
	}
	text, eol := a["text"], a.value("eol")
	if text != "+" && text != "-" && text != "=auto" {
		text = ""
		switch a["crlf"] {
		case "+", "-":
			text = a["crlf"]
		case "=input":
			text = "+"
			eol = "lf"
		}
	}
	if text == "-" {
		c.description = "-text"
		return c, nil
	}
	if eol == "lf" || eol == "crlf" {
		if text == "" {
			text = "+"
		}
	} else {
		eol = ""
	}
	if text != "" {
		c.description = "text"
		if text == "=auto" {
			c.description = "text=auto"
		}
		if eol != "" {
			c.description += " eol=" + eol
		}
	}
	auto := strings.ToLower(r.setting("core", "autocrlf"))
	if r.boolean("core", "autocrlf", false) {
		auto = "true"
	}
	c.enabled = text != "" || auto == "true" || auto == "input"
	c.auto = text == "" || text == "=auto"
	switch {
	case eol != "":
		c.crlf = eol == "crlf"
	case auto == "true":
		c.crlf = true
	case auto == "input":
		c.crlf = false
	default:
		target := strings.ToLower(r.setting("core", "eol"))
		c.crlf = target == "crlf" || (target == "" || target == "native") && runtime.GOOS == "windows"
	}
	return c, nil
}

func (c conversion) expand(data []byte) []byte {
	if !c.enabled || !c.crlf {
		return data
	}
	stats := inspectLines(data)
	if stats.lf == 0 || c.auto && (stats.binary || stats.crlf > 0) {
		return data
	}
	result := make([]byte, 0, len(data)+stats.lf)
	for i, b := range data {
		if b == '\n' && (i == 0 || data[i-1] != '\r') {
			result = append(result, '\r')
		}
		result = append(result, b)
	}
	return result
}

func codec(name string, b []byte, decode bool) (encoding.Encoding, error) {
	var codec encoding.Encoding
	label := strings.ToUpper(strings.ReplaceAll(name, "-", ""))
	bomLE, bomBE := bytes.HasPrefix(b, []byte{0xff, 0xfe}), bytes.HasPrefix(b, []byte{0xfe, 0xff})
	switch label {
	case "", "UTF8":
		return nil, nil
	case "UTF16", "UTF16LE", "UTF16BE", "UTF16LEBOM", "UTF16BEBOM":
		order, policy := unicode.LittleEndian, unicode.IgnoreBOM
		if strings.Contains(label, "BE") || label == "UTF16" && decode && bomBE {
			order = unicode.BigEndian
		}
		if label == "UTF16" || strings.HasSuffix(label, "BOM") {
			policy = unicode.ExpectBOM
		}
		if decode {
			if len(b)%2 != 0 {
				return nil, errors.New("odd byte count in UTF-16 input")
			}
			if policy == unicode.IgnoreBOM && (bomLE || bomBE) {
				return nil, fmt.Errorf("unexpected BOM for %s", name)
			}
			if policy == unicode.ExpectBOM && ((!bomLE && !bomBE) || bomLE && order == unicode.BigEndian || bomBE && order == unicode.LittleEndian) {
				return nil, fmt.Errorf("missing or conflicting BOM for %s", name)
			}
		}
		codec = unicode.UTF16(order, policy)
	default:
		codec, _ = ianaindex.MIME.Encoding(name)
		if codec == nil {
			codec, _ = htmlindex.Get(name)
		}
	}
	if codec == nil {
		return nil, fmt.Errorf("unsupported working-tree-encoding %q", name)
	}
	return codec, nil
}

// Refuse lossy conversion: many charset decoders silently replace invalid
// input. Check the reverse mapping before accepting a new blob.
func transcode(data []byte, name string, decode bool) ([]byte, error) {
	if name == "" || len(data) == 0 {
		return data, nil
	}
	enc, err := codec(name, data, decode)
	if err != nil || enc == nil {
		return data, err
	}
	if !decode {
		if !utf8.Valid(data) {
			return nil, fmt.Errorf("invalid UTF-8 blob for %s", name)
		}
		return enc.NewEncoder().Bytes(data)
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		return nil, err
	}
	back, err := enc.NewEncoder().Bytes(out)
	if err != nil || !bytes.Equal(back, data) {
		return nil, fmt.Errorf("cannot round-trip %s without data loss", name)
	}
	return out, nil
}

var identToken = regexp.MustCompile("\\$Id(:[^\\n$]*)?\\$")

func (r *repo) clean(name string, raw []byte, prior entry, renormalize, check bool) ([]byte, error) {
	source, err := r.workAttrs()
	if err != nil {
		return nil, err
	}
	a, err := source.collect(name)
	if err != nil {
		return nil, err
	}
	if a.value("filter") == "lfs" && !isAttrPath(name) {
		return r.lfsClean(bytes.NewReader(raw), int64(len(raw)), check)
	}
	c, err := r.conversion(a)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	data, err := transcode(raw, c.charset, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	stats := inspectLines(data)
	if c.enabled && !(c.auto && stats.binary) {
		original := data
		preserve := false
		if stats.crlf > 0 && c.auto && !renormalize && prior.id != "" && prior.mode != 0120000 {
			old, err := r.read(prior.id)
			if err != nil {
				return nil, err
			}
			oldStats := inspectLines(old.data)
			preserve = oldStats.crlf > 0 && !oldStats.binary
		}
		if stats.crlf > 0 && !preserve {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		if check && !renormalize {
			safe := strings.ToLower(r.setting("core", "safecrlf"))
			if r.boolean("core", "safecrlf", false) {
				safe = "true"
			}
			if (safe == "true" || safe == "warn") && !bytes.Equal(original, c.expand(data)) {
				err := fmt.Errorf("line endings in %s would change on checkout", name)
				if safe == "true" {
					return nil, err
				}
				fmt.Fprintln(os.Stderr, "warning:", err)
			}
		}
	}
	if c.ident {
		data = identToken.ReplaceAllLiteral(data, []byte("$Id$"))
	}
	return data, nil
}

func (s *attributeSource) checkout(name string, e entry, b []byte) ([]byte, error) {
	a, err := s.collect(name)
	if err != nil {
		return nil, err
	}
	if a.value("filter") == "lfs" && !isAttrPath(name) {
		return s.r.lfsSmudge(b, true)
	}
	c, err := s.r.conversion(a)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if c.ident {
		b = identToken.ReplaceAllFunc(b, func(token []byte) []byte {
			if len(token) > 4 && len(bytes.Fields(token[4:len(token)-1])) > 1 {
				return token
			}
			return []byte("$Id: " + e.id + " $")
		})
	}
	b = c.expand(b)
	out, err := transcode(b, c.charset, false)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if out == nil {
		out = []byte{}
	}
	return out, nil
}
